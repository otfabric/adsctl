// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/otfabric/go-ads/adsmqtt"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/secure"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// mqttFlags are the flags for ADS over MQTT. The broker and the network have variables, too:
// they say where the devices are, as ADSCTL_HOST does.
type mqttFlags struct {
	broker, network              string
	ca, cert, key, name          string
	user, passwordFile, clientID string
	plain, noRetain              bool
	set                          *pflag.FlagSet
	lookup                       func(name string) (string, bool)
}

const (
	mqttVariable        = "ADSCTL_MQTT"
	mqttNetworkVariable = "ADSCTL_MQTT_NETWORK"
)

// mqttVariables are the variables for the files and the login, by the name of the
// flag. They count when a broker is used, and a flag wins over its variable.
// None has a password: ADSCTL_MQTT_PASSWORD_FILE names the file that has it.
var mqttVariables = map[string]string{
	"mqtt-ca": "ADSCTL_MQTT_CA", "mqtt-cert": "ADSCTL_MQTT_CERT", "mqtt-key": "ADSCTL_MQTT_KEY",
	"mqtt-user": "ADSCTL_MQTT_USER", "mqtt-password-file": "ADSCTL_MQTT_PASSWORD_FILE",
}

// flags adds them. The variables count only for a client.
func (f *mqttFlags) flags(p *pflag.FlagSet, cmd *cobra.Command, variables bool) {
	f.set, f.lookup = p, func(string) (string, bool) { return "", false }
	ofBroker, ofNetwork := "", ""
	if variables {
		f.lookup = os.LookupEnv
		ofBroker, ofNetwork = " (env "+mqttVariable+")", " (env "+mqttNetworkVariable+")"
	}
	of := func(flag string) string { // the variable of a flag, for the help
		if variables {
			return " (env " + mqttVariables[flag] + ")"
		}
		return ""
	}
	p.StringVar(&f.broker, "mqtt", "", "Use ADS over MQTT (experimental), through the broker at this `address`; port 8883 by default"+ofBroker)
	p.StringVar(&f.network, "mqtt-network", "", "`Name` of the network at the broker, with which all topics begin"+ofNetwork)
	p.StringVar(&f.ca, "mqtt-ca", "", "PEM `file` with the CA that signed the certificate of the broker"+of("mqtt-ca"))
	p.StringVar(&f.cert, "mqtt-cert", "", "PEM `file` with a certificate for the broker, if it wants one"+of("mqtt-cert"))
	p.StringVar(&f.key, "mqtt-key", "", "PEM `file` with the key of --mqtt-cert, when that has none"+of("mqtt-key"))
	p.StringVar(&f.name, "mqtt-name", "", "The `name` that the certificate of the broker has; the one in --mqtt by default")
	p.StringVar(&f.user, "mqtt-user", "", "`User` at the broker, if it wants a login"+of("mqtt-user"))
	p.StringVar(&f.passwordFile, "mqtt-password-file", "", "`File` with the password of --mqtt-user in its first line"+of("mqtt-password-file"))
	p.StringVar(&f.clientID, "mqtt-client-id", "", "MQTT client `ID`; a random one by default. A broker ends the connection of whoever has the same one")
	p.BoolVar(&f.noRetain, "mqtt-no-retain", false, "Leave no document at the broker that says that this station exists")
	p.BoolVar(&f.plain, "mqtt-insecure-plain", false, "Use no TLS: everybody on the way can read and change the login and all values; port 1883 by default")
	for _, n := range []string{"mqtt", "mqtt-network", "mqtt-name", "mqtt-user", "mqtt-client-id"} {
		_ = cmd.RegisterFlagCompletionFunc(n, cobra.NoFileCompletions)
	}
}

// wanted tells whether to use a broker. instead are the flags that name another way: one of
// them on the command line wins over the variables, and does not go with the flags.
func (f *mqttFlags) wanted(instead ...string) (bool, error) {
	other, given := "", ""
	for _, n := range instead {
		if f.set.Changed(n) {
			other = "--" + n
		}
	}
	f.set.VisitAll(func(p *pflag.Flag) {
		if p.Changed && strings.HasPrefix(p.Name, "mqtt") && given == "" {
			given = "--" + p.Name
		}
	})
	if given != "" && other != "" {
		return false, errs.New(errs.Usage, "usage", "%s and %s are two ways to a device: want one", given, other)
	}
	if other != "" {
		return false, nil
	}
	broker, set := f.lookup(mqttVariable)
	if !f.set.Changed("mqtt") {
		f.broker = broker
	}
	if !f.set.Changed("mqtt-network") {
		f.network, _ = f.lookup(mqttNetworkVariable)
	}
	switch {
	case f.set.Changed("mqtt") || set:
	case given != "":
		return false, errs.New(errs.Usage, "usage", "%s needs --mqtt, the address of the broker", given)
	default:
		return false, nil
	}
	if f.broker == "" || f.network == "" {
		return false, errs.New(errs.Usage, "usage", "ADS over MQTT needs --mqtt and --mqtt-network, the address of the broker and the name of the network")
	}
	for flag, v := range map[string]*string{"mqtt-ca": &f.ca, "mqtt-cert": &f.cert, "mqtt-key": &f.key, "mqtt-user": &f.user, "mqtt-password-file": &f.passwordFile} {
		if !f.set.Changed(flag) {
			*v, _ = f.lookup(mqttVariables[flag])
		}
	}
	return true, nil
}

// named is what the user calls the place that a setting is from: the flag, or
// its variable when the flag was not given.
func (f *mqttFlags) named(flag string) string {
	if _, set := f.lookup(mqttVariables[flag]); set && !f.set.Changed(flag) {
		return mqttVariables[flag]
	}
	return "--" + flag
}

// config reads the files. id is the own AMS NetID.
func (f *mqttFlags) config(a *app, id ams.NetID) (adsmqtt.Config, error) {
	c := adsmqtt.Config{Address: f.broker, Network: f.network, NetID: id, ClientID: f.clientID, Name: "adsctl", NoRetain: f.noRetain, InsecurePlain: f.plain, Timeout: a.timeout}
	usage := func(text string) (adsmqtt.Config, error) { return c, errs.New(errs.Usage, "usage", "%s", text) }
	switch {
	case f.plain && (f.ca != "" || f.cert != "" || f.key != "" || f.name != ""):
		return usage("--mqtt-insecure-plain has no TLS: leave out --mqtt-ca, --mqtt-cert, --mqtt-key and --mqtt-name, and their variables")
	case !f.plain && f.ca == "":
		return usage("--mqtt needs --mqtt-ca, to know the broker, or --mqtt-insecure-plain for no TLS at all")
	case f.key != "" && f.cert == "":
		return usage(f.named("mqtt-key") + " needs --mqtt-cert")
	case (f.user == "") != (f.passwordFile == ""):
		return usage("a login needs --mqtt-user and --mqtt-password-file, or their variables")
	}
	if !f.plain {
		if err := f.tls(&c); err != nil {
			return c, err
		}
	}
	if f.user != "" {
		password, err := readPassword(f.named("mqtt-password-file"), f.passwordFile)
		if err != nil {
			return c, err
		}
		c.Login = secure.NewLogin(f.user, password)
	}
	c.Events = func(e adsmqtt.Event) { a.logger.Info("mqtt", "event", mqttEvent(e)) }
	return c, nil
}

func (f *mqttFlags) tls(c *adsmqtt.Config) error {
	ca, err := readPEM(f.named("mqtt-ca"), f.ca)
	if err != nil {
		return err
	}
	c.TLS = &adsmqtt.TLS{Roots: x509.NewCertPool(), ServerName: f.name}
	if !c.TLS.Roots.AppendCertsFromPEM(ca) {
		return errs.Invalid("%s %s: no certificate in it", f.named("mqtt-ca"), f.ca)
	}
	if f.cert == "" {
		return nil
	}
	cert, err := readPEM(f.named("mqtt-cert"), f.cert)
	if err != nil {
		return err
	}
	key := cert
	if f.key != "" {
		if key, err = readPEM(f.named("mqtt-key"), f.key); err != nil {
			return err
		}
	}
	own, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return errs.Invalid("%s %s: %w", f.named("mqtt-cert"), f.cert, err)
	}
	c.TLS.Certificate = &own
	return nil
}

var mqttEvents = map[adsmqtt.EventKind]string{
	adsmqtt.Dropped: "MessageDropped", adsmqtt.PeerGone: "StationGone", adsmqtt.Limited: "BrokerLimited",
	adsmqtt.Connected: "BrokerConnected", adsmqtt.Lost: "BrokerLost",
}

func mqttEvent(e adsmqtt.Event) string {
	text := mqttEvents[e.Kind]
	if e.Source != (ams.Addr{}) {
		text += " from " + e.Source.String()
	}
	if e.Reason != "" {
		text += ": " + e.Reason
	}
	return output.Safe(text)
}

// mqttStation is what somebody on an MQTT network says about itself.
type mqttStation struct {
	NetID      string `json:"netId"`
	Online     bool   `json:"online"`
	Name       string `json:"name"`
	OSVersion  string `json:"osVersion,omitempty"`
	OSPlatform string `json:"osPlatform,omitempty"`
	TcVersion  string `json:"tcVersion,omitempty"`
}

// stations searches the network at the broker for as long as --timeout says.
func (a *app) stations(ctx context.Context, f *mqttFlags) error {
	// The search publishes nothing, so nobody sees this address.
	c, err := f.config(a, ams.NetID{127, 0, 0, 1, 1, 1})
	if err != nil {
		return err
	}
	all, err := adsmqtt.Discover(ctx, c, a.timeout)
	if err != nil {
		return brokerHint(err)
	}
	list, rows := []mqttStation{}, [][]string{{"NETID", "ONLINE", "NAME", "TWINCAT", "SYSTEM"}}
	for _, s := range all {
		list = append(list, mqttStation{s.NetID.String(), s.Online, s.Name, s.OSVersion, s.OSPlatform, s.TcVersion})
		online := "no"
		if s.Online {
			online = "yes"
		}
		rows = append(rows, []string{s.NetID.String(), online, output.Safe(s.Name), output.Safe(s.TcVersion), output.Safe(strings.TrimSpace(s.OSPlatform + " " + s.OSVersion))})
	}
	text := output.Table(rows)
	if len(all) == 0 {
		text = fmt.Sprintf("no station on the network %s said that it is there within %s", output.Safe(f.network), a.timeout.Round(time.Millisecond))
	}
	return a.result("discover", text, struct {
		Stations []mqttStation `json:"stations"`
	}{list})
}

// brokerHint adds one to the error of a connection to the broker.
func brokerHint(err error) error {
	e := *errs.Classify(err)
	_, untrusted := errors.AsType[*tls.CertificateVerificationError](err)
	switch {
	case untrusted:
		e.Kind, e.Code = errs.Transport, "tls_untrusted"
		e.Hint = "compare --mqtt-ca and the name in --mqtt with the certificate of the MQTT broker. A certificate that was not expected can also mean that somebody is in between"
	case errors.Is(err, packets.ErrorRefusedBadUsernameOrPassword), errors.Is(err, packets.ErrorRefusedNotAuthorised):
		e.Kind, e.Code = errs.Permission, "broker_refused"
		e.Hint = "the MQTT broker does not accept --mqtt-user with this password, or the certificate in --mqtt-cert"
	case e.Kind == errs.Internal: // the broker answered with another refusal, or not with MQTT
		e.Kind, e.Code = errs.Transport, "network"
	}
	if e.Hint == "" && (e.Kind == errs.Timeout || e.Kind == errs.Transport) {
		e.Hint = "no connection to the MQTT broker: check --mqtt, the network, --mqtt-ca, the login, and its right to the topics of --mqtt-network"
	}
	return &e
}
