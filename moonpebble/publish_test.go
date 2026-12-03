package main

import (
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

// A real broker in-process: checks the discovery topics and payloads Home
// Assistant will see, and that the button command reaches us.
func TestMQTTDiscovery(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	srv := mochi.New(&mochi.Options{InlineClient: true})
	srv.AddHook(new(auth.AllowHook), nil)
	if err := srv.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()

	var mu sync.Mutex
	got := map[string][]byte{}
	watch := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://" + addr).SetClientID("watch"))
	if tok := watch.Connect(); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatal(tok.Error())
	}
	watch.Subscribe("#", 0, func(_ mqtt.Client, m mqtt.Message) {
		mu.Lock()
		got[m.Topic()] = m.Payload()
		mu.Unlock()
	}).Wait()

	pressed := make(chan string, 1)
	p, err := newMQTTPublisher("tcp://"+addr, "", "", func(k string) { pressed <- k })
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	u := User{ID: 7, Name: "Ana", Person: "person.ana"}
	defs := personEntities(u, userSlug(u), "km")
	d := defs["u7_distance_today"]
	if err := p.Publish(d, "12.30", map[string]any{"person": "person.ana"}); err != nil {
		t.Fatal(err)
	}
	btn := EntityDef{Component: "button", Key: "backfill", ObjectID: "moonpebble_import_history", Name: "Import recorder history", Device: Device{ID: "moonpebble", Name: "Moonpebble"}, Precision: -1}
	p.Publish(btn, "", nil)

	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		cfg, ok1 := got["homeassistant/sensor/moonpebble/u7_distance_today/config"]
		state, ok2 := got["moonpebble/u7_distance_today/state"]
		_, ok3 := got["homeassistant/button/moonpebble/backfill/config"]
		mu.Unlock()
		if ok1 && ok2 && ok3 {
			var c map[string]any
			json.Unmarshal(cfg, &c)
			if c["unique_id"] != "moonpebble_u7_distance_today" || c["default_entity_id"] != "sensor.moonpebble_ana_distance_today" ||
				c["device_class"] != "distance" || c["unit_of_measurement"] != "km" || c["state_topic"] != "moonpebble/u7_distance_today/state" {
				t.Fatalf("discovery config: %s", cfg)
			}
			dev := c["device"].(map[string]any)
			if dev["name"] != "Moonpebble Ana" || dev["via_device"] != "moonpebble" {
				t.Fatalf("device: %v", dev)
			}
			if string(state) != "12.30" {
				t.Fatalf("state = %s", state)
			}
			break
		}
		if time.Now().After(deadline) {
			mu.Lock()
			var topics []string
			for k := range got {
				topics = append(topics, k)
			}
			mu.Unlock()
			t.Fatalf("missing topics; saw %s", strings.Join(topics, ", "))
		}
		time.Sleep(50 * time.Millisecond)
	}
	watch.Publish("moonpebble/cmd/backfill", 1, false, "PRESS")
	select {
	case k := <-pressed:
		if k != "backfill" {
			t.Fatalf("pressed %q", k)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("button press never arrived")
	}
}
