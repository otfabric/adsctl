// SPDX-License-Identifier: MIT

package cmd

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/otfabric/go-ads/adsserial"
	"github.com/otfabric/go-serial"

	"github.com/otfabric/adsctl/internal/errs"
)

// serialFlags are the flags for ADS over a serial line.
type serialFlags struct {
	port, format  string
	baud          int
	address, peer uint8
	set           *pflag.FlagSet
}

// serialLine is what they say.
type serialLine struct {
	open adsserial.Open
	adsserial.Config
}

func (f *serialFlags) flags(p *pflag.FlagSet, cmd *cobra.Command) {
	f.set = p
	p.StringVar(&f.port, "serial", "", "Use ADS over the serial line at this `port` (experimental), such as /dev/ttyUSB0 or COM3, in place of --host")
	p.IntVar(&f.baud, "serial-baud", int(serial.Baud9600), "`Speed` of the line")
	p.StringVar(&f.format, "serial-format", "8N1", "`Form` of a byte: 8 data bits, parity N, E or O, and stop bits")
	p.Uint8Var(&f.address, "serial-address", 0, "`Address` of adsctl on the line, for one with more than two devices")
	p.Uint8Var(&f.peer, "serial-peer", 0, "`Address` of the device on the line")
	for _, n := range []string{"serial-baud", "serial-format", "serial-address", "serial-peer"} {
		_ = cmd.RegisterFlagCompletionFunc(n, cobra.NoFileCompletions)
	}
}

// line returns nil when no serial line is asked for.
func (f *serialFlags) line() (*serialLine, error) {
	given := ""
	f.set.VisitAll(func(p *pflag.Flag) {
		if p.Changed && strings.HasPrefix(p.Name, "serial") && given == "" {
			given = "--" + p.Name
		}
	})
	switch {
	case given == "":
		return nil, nil
	case f.port == "":
		return nil, errs.New(errs.Usage, "usage", "%s needs --serial, the port", given)
	}
	for _, other := range []string{"host", "local-router", "mqtt"} {
		if f.set.Changed(other) {
			return nil, errs.New(errs.Usage, "usage", "--serial and --%s are two ways to a device: want one", other)
		}
	}
	wrong := func() (*serialLine, error) {
		return nil, errs.New(errs.Usage, "usage", "--serial-format %q: want 8 data bits, N, E or O, and 1 or 2 stop bits, such as 8N1", f.format)
	}
	if len(f.format) != 3 {
		return wrong()
	}
	parity, ok := map[byte]serial.Parity{'N': serial.ParityNone, 'E': serial.ParityEven, 'O': serial.ParityOdd}[f.format[1]&^0x20]
	bits, stop := f.format[0]-'0', f.format[2]-'0'
	if !ok || bits != 8 || stop < 1 || stop > 2 {
		return wrong()
	}
	if f.baud <= 0 {
		return nil, errs.New(errs.Usage, "usage", "--serial-baud %d: want more than 0", f.baud)
	}
	return &serialLine{
		adsserial.Port(serial.Config{Address: f.port, BaudRate: serial.BaudRate(f.baud), DataBits: serial.DataBits(bits), Parity: parity, StopBits: serial.StopBits(stop)}),
		adsserial.Config{Address: f.address, Peer: f.peer},
	}, nil
}

// serialHint adds a hint to the error of a port that does not open.
func serialHint(err error, port string) error {
	e := *errs.Classify(err)
	e.Hint = "cannot use the serial port " + port + ": does it exist, may you use it, and has no other program opened it?"
	return &e
}
