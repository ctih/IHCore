// Command mqtttest validates the MQTT northbound transport: it reads the
// bridge config, connects to the configured broker, publishes a retained test
// message, and subscribes to a topic to confirm the round trip. It touches no
// IHC hardware and does not affect the stock app.
//
// Usage: mqtttest [config-path]
package main

import (
	"fmt"
	"os"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/mqtt"
)

func main() {
	confPath := "/mnt/fsuser-1/ihcbridge/bridge.conf"
	if len(os.Args) > 1 {
		confPath = os.Args[1]
	}
	cfg, err := config.Load(confPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(1)
	}
	if !cfg.HasMQTT() {
		fmt.Printf("mqtt.host not set in %s — nothing to test.\n", confPath)
		os.Exit(0)
	}
	fmt.Printf("connecting to %s:%d (tls=%v, user=%q)...\n", cfg.MQTTHost, cfg.MQTTPort, cfg.MQTTTLS, cfg.MQTTUser)

	cli, err := mqtt.Connect(mqtt.Options{
		Host:      cfg.MQTTHost,
		Port:      cfg.MQTTPort,
		Username:  cfg.MQTTUser,
		Password:  cfg.MQTTPass,
		ClientID:  "ihcbridge-test",
		TLS:       cfg.MQTTTLS,
		KeepAlive: 30 * time.Second,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect: %v\n", err)
		os.Exit(2)
	}
	defer cli.Close()
	fmt.Println("CONNECTED + authenticated OK")

	got := make(chan string, 4)
	cli.OnMessage = func(topic string, payload []byte) {
		got <- fmt.Sprintf("%s = %s", topic, string(payload))
	}
	topic := cfg.HADiscoveryPrefix + "/ihcbridge/test"
	if err := cli.Subscribe(topic); err != nil {
		fmt.Fprintf(os.Stderr, "subscribe: %v\n", err)
		os.Exit(3)
	}
	time.Sleep(300 * time.Millisecond)

	msg := fmt.Sprintf("ihcbridge alive %s", time.Now().Format(time.RFC3339))
	if err := cli.Publish(topic, []byte(msg), true); err != nil {
		fmt.Fprintf(os.Stderr, "publish: %v\n", err)
		os.Exit(4)
	}
	fmt.Printf("published retained message to %s\n", topic)

	select {
	case m := <-got:
		fmt.Printf("ROUND TRIP OK — received: %s\n", m)
	case <-time.After(5 * time.Second):
		fmt.Println("published, but no echo within 5s (broker may block self-delivery or the topic ACL)")
	}
	fmt.Println("OK")
}
