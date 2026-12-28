// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/otfabric/go-ads/adsserial"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

func TestSerialFlags(t *testing.T) {
	missing := t.TempDir() + "/none"
	on := func(args ...string) []string {
		return append([]string{"state", "-t", "192.0.2.10.1.1", "--source", "192.0.2.30.1.1", "--timeout", "300ms"}, args...)
	}
	for _, s := range []tried{
		{2, "--serial-baud needs --serial", on("--serial-baud", "19200")},
		{2, "--serial and --host are two ways", on("--serial", missing, "-H", "192.0.2.1")},
		{2, "--serial and --mqtt are two ways", on("--serial", missing, "--mqtt", "192.0.2.1")},
		{2, `--serial-format "8X1"`, on("--serial", missing, "--serial-format", "8X1")},
		{2, `--serial-format "7N1"`, on("--serial", missing, "--serial-format", "7N1")},
		{2, `--serial-format "8N"`, on("--serial", missing, "--serial-format", "8N")},
		{2, "--serial-baud 0", on("--serial", missing, "--serial-baud", "0")},
		{2, "has no Secure ADS", on("--serial", missing, "--tls-cert", "x.pem")},
		{2, "--serial needs --source", []string{"state", "-t", "192.0.2.10.1.1", "--serial", missing}},
		{4, "cannot use the serial port", on("--serial", missing, "--serial-format", "8e2")},
	} {
		s.run(t, nil)
	}
}

// A line in memory takes the place of the port.
func TestSerial(t *testing.T) {
	ends := make(chan io.ReadWriteCloser, 1)
	here := func(context.Context) (io.ReadWriteCloser, error) {
		a, b := net.Pipe()
		ends <- b
		return a, nil
	}
	there := func(ctx context.Context) (io.ReadWriteCloser, error) {
		select {
		case c := <-ends:
			return c, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	id, peer := ams.NetID{192, 0, 2, 10, 1, 1}, ams.NetID{192, 0, 2, 30, 1, 1}
	s, err := server.New(ams.Addr{NetID: id, Port: 851}, server.WithPeer(peer))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if ln, err := adsserial.Listen(t.Context(), there, adsserial.Config{}, peer); err == nil {
			_ = s.Serve(ln)
		}
	}()
	t.Cleanup(func() { _ = s.Close() })
	target := target{line: &serialLine{open: here}, set: pflag.NewFlagSet("", pflag.ContinueOnError)}
	own := client.WithLocalAddr(ams.Addr{NetID: peer, Port: 33000})
	c, err := target.dial(t.Context(), []client.Option{own})
	if err != nil {
		t.Fatal(err)
	}
	if e := errs.Classify(target.notAnswered(context.DeadlineExceeded, c)); !strings.Contains(e.Hint, "speak ADS on this line") {
		t.Errorf("%+v", e)
	}
	if _, err := c.Device(s.Addr()).State(t.Context()); err != nil {
		t.Error(err)
	}
	_ = c.Close()
	again, err := target.dialSession(t.Context(), client.Reconnect{}, []client.Option{own})
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Close(); err != nil {
		t.Error(err)
	}
}
