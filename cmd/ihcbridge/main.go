// Command ihcbridge is the Phase 1 Home Assistant bridge daemon. It runs on the
// controller alongside the stock app and connects the IHC installation to Home
// Assistant:
//
//   - reads resource state from the stock app's local Open API (southbound),
//   - publishes Home Assistant MQTT auto-discovery so entities appear
//     automatically, mirrors live state, and
//   - turns HA commands into Open API setValues (northbound).
//
// Wired inputs become binary_sensor entities; wired outputs become switch
// entities. Resource names are IDs for now (project-file parsing for friendly
// names is a later step).
package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/ha"
	"ihc-fw/internal/mqtt"
	"ihc-fw/internal/openapi"
)

const defaultConf = "/mnt/fsuser-1/ihcbridge/bridge.conf"

type resource struct {
	id        int
	component string
}

type bridge struct {
	cfg  *config.Config
	oc   *openapi.Client
	mc   *mqtt.Client
	byID map[int]resource
	ids  []int
}

func callCtx(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

func main() {
	confPath := defaultConf
	if v := os.Getenv("IHCBRIDGE_CONF"); v != "" {
		confPath = v
	}
	if len(os.Args) > 1 {
		confPath = os.Args[1]
	}
	cfg, err := config.Load(confPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if !cfg.HasOpenAPICreds() {
		log.Fatalf("openapi.user/openapi.pass not set in %s", confPath)
	}
	if !cfg.HasMQTT() {
		log.Fatalf("mqtt.host not set in %s", confPath)
	}
	log.SetFlags(log.LstdFlags)
	b := &bridge{cfg: cfg, byID: map[int]resource{}}

	// --- MQTT ---
	mc, err := mqtt.Connect(mqtt.Options{
		Host: cfg.MQTTHost, Port: cfg.MQTTPort,
		Username: cfg.MQTTUser, Password: cfg.MQTTPass,
		ClientID: "ihcbridge", TLS: cfg.MQTTTLS, KeepAlive: 30 * time.Second,
	})
	if err != nil {
		log.Fatalf("mqtt connect: %v", err)
	}
	defer mc.Close()
	b.mc = mc
	log.Printf("MQTT connected to %s:%d", cfg.MQTTHost, cfg.MQTTPort)

	// --- Open API ---
	b.oc = openapi.New(cfg.OpenAPIEndpoint)
	if err := b.authenticate(); err != nil {
		log.Fatalf("openapi auth: %v", err)
	}
	log.Printf("Open API authenticated at %s", cfg.OpenAPIEndpoint)

	// --- discover resources ---
	if err := b.discover(); err != nil {
		log.Fatalf("discover: %v", err)
	}
	log.Printf("discovered %d resources", len(b.ids))

	// --- HA auto-discovery ---
	b.publishDiscovery()
	log.Printf("published HA discovery for %d entities (prefix %q)", len(b.ids), cfg.HADiscoveryPrefix)

	// --- commands ---
	mc.OnMessage = b.onCommand
	if err := mc.Subscribe(ha.CommandWildcard); err != nil {
		log.Printf("subscribe commands: %v", err)
	}

	// --- initial state ---
	b.publishAllStates()
	log.Printf("published initial state")

	// --- subscribe + event loop ---
	if err := b.subscribe(); err != nil {
		log.Printf("enableSubscription: %v", err)
	}
	log.Printf("entering event loop")
	b.eventLoop()
}

func (b *bridge) authenticate() error {
	ctx, cancel := callCtx(20 * time.Second)
	defer cancel()
	ok, _, err := b.oc.Authenticate(ctx, b.cfg.OpenAPIUser, b.cfg.OpenAPIPass)
	if err != nil {
		return err
	}
	if !ok {
		return errAuthRejected
	}
	return nil
}

var errAuthRejected = &bridgeError{"authentication rejected"}

type bridgeError struct{ s string }

func (e *bridgeError) Error() string { return e.s }

func (b *bridge) discover() error {
	ctx, cancel := callCtx(20 * time.Second)
	defer cancel()
	ins, _, err := b.oc.GetDatalineInputIDs(ctx)
	if err != nil {
		return err
	}
	outs, _, err := b.oc.GetDatalineOutputIDs(ctx)
	if err != nil {
		return err
	}
	for _, r := range ins {
		b.byID[r.ResourceID] = resource{r.ResourceID, ha.BinarySensor}
	}
	for _, r := range outs {
		b.byID[r.ResourceID] = resource{r.ResourceID, ha.Switch}
	}
	for id := range b.byID {
		b.ids = append(b.ids, id)
	}
	return nil
}

func (b *bridge) publishDiscovery() {
	for id, r := range b.byID {
		topic := ha.DiscoveryTopic(b.cfg.HADiscoveryPrefix, r.component, id)
		payload := ha.DiscoveryPayload(r.component, id, b.cfg.HADeviceName)
		if err := b.mc.Publish(topic, payload, true); err != nil {
			log.Printf("discovery publish id %d: %v", id, err)
			return
		}
	}
}

func (b *bridge) publishAllStates() {
	const batch = 50
	for i := 0; i < len(b.ids); i += batch {
		end := i + batch
		if end > len(b.ids) {
			end = len(b.ids)
		}
		chunk := b.ids[i:end]
		ctx, cancel := callCtx(20 * time.Second)
		vals, _, err := b.oc.GetValues(ctx, chunk)
		cancel()
		if err != nil {
			log.Printf("getValues: %v", err)
			continue
		}
		for j, v := range vals {
			if j < len(chunk) {
				b.publishState(chunk[j], v)
			}
		}
	}
}

func (b *bridge) publishState(id int, v openapi.ResourceValue) {
	if v.Bool != nil {
		_ = b.mc.Publish(ha.StateTopic(id), []byte(ha.BoolState(*v.Bool)), true)
	}
}

func (b *bridge) subscribe() error {
	ctx, cancel := callCtx(20 * time.Second)
	defer cancel()
	return b.oc.EnableSubscription(ctx, b.ids)
}

func (b *bridge) eventLoop() {
	for {
		ctx, cancel := callCtx(45 * time.Second)
		events, _, err := b.oc.WaitForEvents(ctx, 30)
		cancel()
		if err != nil {
			log.Printf("waitForEvents: %v — re-authenticating", err)
			time.Sleep(2 * time.Second)
			if err := b.authenticate(); err != nil {
				log.Printf("re-auth failed: %v", err)
				time.Sleep(5 * time.Second)
				continue
			}
			_ = b.subscribe()
			continue
		}
		for _, ev := range events {
			b.publishState(ev.ResourceID, ev.Value)
			if ev.Value.Bool != nil {
				log.Printf("event: id %d -> %s", ev.ResourceID, ha.BoolState(*ev.Value.Bool))
			}
		}
	}
}

// onCommand handles an inbound HA command on ihc/<id>/set.
func (b *bridge) onCommand(topic string, payload []byte) {
	parts := strings.Split(topic, "/")
	if len(parts) != 3 || parts[0] != "ihc" || parts[2] != "set" {
		return
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil {
		return
	}
	r, ok := b.byID[id]
	if !ok || r.component != ha.Switch {
		return // only outputs are controllable
	}
	s := strings.TrimSpace(string(payload))
	on := strings.EqualFold(s, "ON") || s == "1" || strings.EqualFold(s, "true")
	go func() {
		ctx, cancel := callCtx(15 * time.Second)
		defer cancel()
		okSet, err := b.oc.SetBoolean(ctx, id, on)
		if err != nil {
			log.Printf("command id %d -> %v: error %v", id, on, err)
			return
		}
		log.Printf("command id %d -> %v (accepted=%v)", id, on, okSet)
	}()
}
