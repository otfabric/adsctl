// SPDX-License-Identifier: MIT

package cmd

import (
	"crypto/tls"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// broker is as much of an MQTT broker as the tests need. The interoperability tests use a
// real one.
type broker struct {
	t      *testing.T
	ln     net.Listener
	refuse func(topic string) bool                    // to subscribe
	mute   func(topic string) bool                    // no answer to that
	login  func(p *packets.ConnectPacket) byte        // the return code
	change func(p *packets.PublishPacket) (times int) // nil: every message once

	wg       sync.WaitGroup
	mu       sync.Mutex
	members  map[string]*member
	retained map[string]*packets.PublishPacket
	seen     []packets.PublishPacket
	logins   []packets.ConnectPacket
}

type member struct {
	conn   net.Conn
	mu     sync.Mutex
	topics []string
	will   *packets.PublishPacket
	over   chan struct{}
}

func startBroker(t *testing.T) *broker { return startBrokerTLS(t, nil) }

func startBrokerTLS(t *testing.T, cfg *tls.Config) *broker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if cfg != nil {
		ln = tls.NewListener(ln, cfg)
	}
	b := &broker{t: t, ln: ln, members: map[string]*member{}, retained: map[string]*packets.PublishPacket{}}
	b.wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			b.wg.Go(func() { b.serve(c) })
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		b.cut()
		b.wg.Wait()
	})
	return b
}

// cut ends all connections.
func (b *broker) cut() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range b.members {
		_ = m.conn.Close()
	}
}

func (b *broker) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	first, err := packets.ReadPacket(c)
	if err != nil {
		return
	}
	hello, ok := first.(*packets.ConnectPacket)
	if !ok {
		return
	}
	if b.login != nil {
		if code := b.login(hello); code != 0 {
			no := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
			no.ReturnCode = code
			_ = no.Write(c)
			return
		}
	}
	m := &member{conn: c, over: make(chan struct{})}
	defer close(m.over)
	if hello.WillFlag {
		m.will = publishPacket(hello.WillTopic, hello.WillMessage, hello.WillRetain)
	}
	b.mu.Lock()
	old := b.members[hello.ClientIdentifier]
	b.members[hello.ClientIdentifier] = m
	b.logins = append(b.logins, *hello)
	b.mu.Unlock()
	if old != nil { // its will goes out before the new one hears anything
		_ = old.conn.Close()
		<-old.over
	}
	defer func() {
		b.mu.Lock()
		if b.members[hello.ClientIdentifier] == m {
			delete(b.members, hello.ClientIdentifier)
		}
		b.mu.Unlock()
		if m.will != nil {
			b.publish(m.will)
		}
	}()
	m.send(packets.NewControlPacket(packets.Connack))
	for {
		p, err := packets.ReadPacket(c)
		if err != nil {
			return
		}
		switch p := p.(type) {
		case *packets.SubscribePacket:
			b.subscribe(m, p)
		case *packets.PublishPacket:
			b.publish(p)
			if p.Qos == 1 { // as a broker does: the last word of a station waits for it
				ack := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
				ack.MessageID = p.MessageID
				m.send(ack)
			}
		case *packets.PingreqPacket:
			m.send(packets.NewControlPacket(packets.Pingresp))
		case *packets.DisconnectPacket:
			m.will = nil
			return
		}
	}
}

func (b *broker) subscribe(m *member, p *packets.SubscribePacket) {
	ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
	ack.MessageID = p.MessageID
	if b.refuse != nil && b.refuse(p.Topics[0]) {
		ack.ReturnCodes = []byte{0x80}
		m.send(ack)
		return
	}
	if b.mute != nil && b.mute(p.Topics[0]) {
		return
	}
	ack.ReturnCodes = []byte{0}
	b.mu.Lock()
	defer b.mu.Unlock()
	m.topics = append(m.topics, p.Topics[0])
	m.send(ack)
	for topic, r := range b.retained {
		if topicMatches(p.Topics[0], topic) {
			q := publishPacket(topic, r.Payload, true)
			m.send(q)
		}
	}
}

func (b *broker) publish(p *packets.PublishPacket) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seen = append(b.seen, *p)
	if p.Retain {
		b.retained[p.TopicName] = p
	}
	times := 1
	if b.change != nil {
		times = b.change(p)
	}
	for _, m := range b.members {
		for _, topic := range m.topics {
			for range times {
				if topicMatches(topic, p.TopicName) {
					m.send(publishPacket(p.TopicName, p.Payload, false))
				}
			}
		}
	}
}

func (m *member) send(p packets.ControlPacket) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = p.Write(m.conn) // when it fails, its reader ends
}

func publishPacket(topic string, data []byte, retain bool) *packets.PublishPacket {
	p := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
	p.TopicName, p.Payload, p.Retain = topic, data, retain
	return p
}

func topicMatches(filter, topic string) bool {
	f, t := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, part := range f {
		if part == "#" {
			return true
		}
		if i >= len(t) || part != "+" && part != t[i] {
			return false
		}
	}
	return len(f) == len(t)
}

// drop ends the connection of one client, and leaves the others.
func (b *broker) drop(clientID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m := b.members[clientID]; m != nil {
		_ = m.conn.Close()
	}
}
