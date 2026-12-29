package app

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"ihc-fw/internal/ha"
	"ihc-fw/internal/mqtt"
	"ihc-fw/internal/northbound"
)

// MQTT supervision.
//
// The MQTT client is a single connection with no reconnect of its own. The
// supervisor owns (re)connecting: at start the broker is often unreachable
// because WiFi is still associating, and later the link can drop (WiFi roam or
// outage, broker restart). It redials with backoff for as long as MQTT is
// configured. The HA bridge is built once per configuration and talks through
// an mqttLink, so a reconnect swaps the connection underneath it and resyncs
// (subscribe + discovery + state) without registering more change publishers.

var errMQTTDown = errors.New("mqtt: not connected")

// mqttLink is the bridge's publisher: it forwards to the current connection.
type mqttLink struct {
	mu sync.Mutex
	c  *mqtt.Client
}

func (l *mqttLink) set(c *mqtt.Client) {
	l.mu.Lock()
	l.c = c
	l.mu.Unlock()
}

func (l *mqttLink) get() *mqtt.Client {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.c
}

func (l *mqttLink) Publish(topic string, payload []byte, retain bool) error {
	c := l.get()
	if c == nil {
		return errMQTTDown
	}
	return c.Publish(topic, payload, retain)
}

func (l *mqttLink) Subscribe(filter string) error {
	c := l.get()
	if c == nil {
		return errMQTTDown
	}
	return c.Subscribe(filter)
}

// kickMQTT wakes the supervisor (config changed); never blocks.
func (a *App) kickMQTT() {
	select {
	case a.mqttKick <- struct{}{}:
	default:
	}
}

// superviseMQTT keeps the MQTT/HA northbound connected while it is configured.
func (a *App) superviseMQTT(stop <-chan struct{}) {
	const idle = time.Hour // nothing configured: wait for a kick
	backoff := time.Duration(0)
	failures := 0
	for {
		a.mu.Lock()
		c := a.mq
		a.mu.Unlock()
		if c != nil {
			select {
			case <-stop:
				return
			case <-a.mqttKick:
				continue
			case <-c.Done():
				a.mu.Lock()
				lost := a.mq == c
				if lost {
					a.mq = nil
				}
				a.mu.Unlock()
				backoff = 0
				if lost {
					log.Printf("mqtt: connection lost — reconnecting")
					backoff = 2 * time.Second
				}
				continue
			}
		}

		select {
		case <-stop:
			return
		case <-a.mqttKick:
			backoff, failures = 0, 0
		case <-time.After(backoff):
		}

		a.mu.Lock()
		has, cur := a.cfg.HasMQTT(), a.mq
		a.mu.Unlock()
		if cur != nil {
			continue
		}
		if !has {
			backoff = idle
			continue
		}
		if err := a.connectMQTT(); err != nil {
			failures++
			if failures == 1 || failures%20 == 0 {
				log.Printf("mqtt: %v (retrying, attempt %d)", err, failures)
			}
			backoff = min(max(backoff*2, 5*time.Second), time.Minute)
			continue
		}
		if failures > 0 {
			log.Printf("mqtt: connected on retry %d", failures)
		}
		backoff, failures = 0, 0
	}
}

// mqttClientID is this controller's name at the broker. A broker disconnects the
// older of two connections with the same name, so every controller has its own: the
// end of the address of its built-in network port.
func mqttClientID() string {
	b, _ := os.ReadFile("/sys/class/net/eth0/address")
	return clientIDFor(string(b))
}

func clientIDFor(mac string) string {
	const name = "ihc-controller"
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil || len(hw) != 6 {
		return name
	}
	return fmt.Sprintf("%s-%x", name, []byte(hw[3:]))
}

// connectMQTT dials the broker once and attaches (or builds) the HA bridge.
func (a *App) connectMQTT() error {
	a.mu.Lock()
	opts := mqtt.Options{
		Host: a.cfg.MQTTHost, Port: a.cfg.MQTTPort,
		Username: a.cfg.MQTTUser, Password: a.cfg.MQTTPass,
		TLS: a.cfg.MQTTTLS, ClientID: mqttClientID(),
		WillTopic: ha.StatusTopic, WillPayload: ha.Offline,
	}
	epoch := a.mqEpoch
	prefix, devName := a.cfg.HADiscoveryPrefix, a.cfg.HADeviceName
	sel := a.haSelection()
	nb, link := a.nb, a.mqLink
	a.mu.Unlock()

	c, err := mqtt.Connect(opts)
	if err != nil {
		return err
	}
	fresh := nb == nil || link == nil
	if fresh {
		link = &mqttLink{}
		nb = northbound.New(a.rt.Eng, a.homeResources(), link, a.rt.Loop.Submit, northbound.Options{
			Prefix: prefix, Device: devName, Version: a.version, Select: sel, Known: a.loadAnnounced(), Save: a.saveAnnounced, Driven: a.hueDriven()})
	}
	link.set(c)
	c.OnMessage = nb.HandleCommand

	a.mu.Lock()
	if a.mqEpoch != epoch { // the settings changed while we were calling the broker
		a.mu.Unlock()
		_ = c.Close()
		return nil
	}
	a.mq, a.nb, a.mqLink = c, nb, link
	a.mu.Unlock()

	if fresh {
		err = nb.Start()
	} else {
		err = nb.Resync()
	}
	if err != nil {
		_ = c.Close()
		a.mu.Lock()
		if a.mq == c {
			a.mq = nil
		}
		a.mu.Unlock()
		return err
	}
	log.Printf("mqtt/HA northbound: %d entities exposed to %s:%d", nb.Count(), opts.Host, opts.Port)
	return nil
}

// reconnectMQTT applies an MQTT/HA settings change: drop the connection and the
// bridge (prefix/device/exclusions may have changed) and let the supervisor
// connect afresh — or stay down if MQTT was turned off. Then nothing of it is left:
// the bridge leaves the engine and its memory goes back to the system.
func (a *App) reconnectMQTT() {
	a.mu.Lock()
	mq, nb, link, on := a.mq, a.nb, a.mqLink, a.cfg.HasMQTT()
	a.mq, a.nb, a.mqLink = nil, nil, nil
	a.mqEpoch++
	a.mu.Unlock()
	if nb != nil {
		nb.Stop()
	}
	if link != nil {
		link.set(nil)
	}
	if mq != nil {
		_ = mq.Close()
	}
	if !on && nb != nil {
		debug.FreeOSMemory()
	}
	a.kickMQTT()
}
