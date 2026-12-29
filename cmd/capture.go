// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/capture"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

func newCaptureCmd(a *app) *cobra.Command {
	cmd := group("capture", "Explain a recording of ADS traffic", `What a file of Wireshark, tcpdump or Network Monitor has of ADS: who asked what, how long the
answers took, and what failed. These commands need no device and no rights.`, "  adsctl capture summary problem.pcapng")
	cmd.AddCommand(newCaptureSummaryCmd(a), newCaptureListCmd(a))
	return cmd
}

func openCapture(a *app, name string) (*capture.Recording, error) {
	r, err := capture.Open(name)
	switch {
	case errors.Is(err, capture.ErrFormat):
		return nil, errs.Invalid("%s: %w", name, err)
	case err != nil:
		return nil, errs.Invalid("%w", err)
	}
	if len(r.Logins) > 0 {
		a.warn("the recording has %d requests for a route, each with a user name and a password in clear: keep the file secret", len(r.Logins))
	}
	return r, nil
}

type captureTimes struct {
	Count    int    `json:"count"`
	Negative int    `json:"negative,omitempty"`
	Min      int64  `json:"minMicroseconds"`
	Median   int64  `json:"medianMicroseconds"`
	P95      *int64 `json:"p95Microseconds,omitempty"`
	P99      *int64 `json:"p99Microseconds,omitempty"`
	Max      int64  `json:"maxMicroseconds"`
}

func newCaptureTimes(t capture.Times) *captureTimes {
	if t.Count+t.Negative == 0 {
		return nil
	}
	percentile := func(d time.Duration, least int) *int64 {
		n := d.Microseconds()
		if t.Count < least {
			return nil
		}
		return &n
	}
	return &captureTimes{t.Count, t.Negative, t.Min.Microseconds(), t.Median.Microseconds(), percentile(t.P95, 20), percentile(t.P99, 100), t.Max.Microseconds()}
}

type captureTraffic struct {
	Client    string        `json:"client"`
	Device    string        `json:"device"`
	Operation string        `json:"operation"`
	Command   uint16        `json:"command"`
	Group     uint32        `json:"indexGroup"`
	Requests  int           `json:"requests"`
	Answers   int           `json:"answers"`
	Failed    int           `json:"failed"`
	Sent      int           `json:"sentBytes"`
	Received  int           `json:"receivedBytes"`
	Times     *captureTimes `json:"times,omitempty"`
}

type captureSubscription struct {
	Client    string `json:"client"`
	Device    string `json:"device"`
	Handle    uint32 `json:"handle"`
	Requested bool   `json:"requested"`
	Name      string `json:"name,omitempty"`
	Group     uint32 `json:"indexGroup,omitempty"`
	Offset    uint32 `json:"indexOffset,omitempty"`
	Cycle     string `json:"cycle,omitempty"`
	Frame     int    `json:"frame"`
	Samples   int    `json:"samples"`
	Bytes     int    `json:"bytes"`
	Ended     bool   `json:"ended"`
}

type captureQuality struct {
	Packets     int            `json:"packets"`
	Messages    int            `json:"messages"`
	Other       map[string]int `json:"other"`
	Repeated    int            `json:"repeatedBytes"`
	Gaps        int            `json:"gaps"`
	Conflicts   int            `json:"conflicts"`
	Incomplete  int            `json:"incomplete"`
	Unanswered  int            `json:"unanswered"`
	Unrequested int            `json:"unrequested"`
	Malformed   int            `json:"malformed"`
	Unknown     int            `json:"unknownSamples"`
	LeftOut     int            `json:"leftOutItems"`
	Dropped     int            `json:"droppedFrames"`
}

// notes are the lines about what is missing in a recording.
func (q captureQuality) notes() string {
	var b strings.Builder
	for _, n := range []struct {
		count int
		text  string
	}{
		{q.Gaps, "directions of a connection have a gap; nothing after it was read"},
		{q.Conflicts, "directions of a connection have bytes that are no ADS, or came twice with other content; nothing after them was read"},
		{q.Incomplete, "directions of a connection end in the middle of a message"},
		{q.Unanswered, "requests have no answer in the recording; it can have come later"},
		{q.Unrequested, "answers have no request in the recording"},
		{q.Unknown, "samples are from subscriptions that began before the recording"},
		{q.Malformed, "messages are not as their command says"},
		{q.LeftOut, "parts of sum commands, subscriptions or their samples were left out: there are too many"},
		{q.Dropped, "frames were dropped by the recorder"},
	} {
		if n.count > 0 {
			fmt.Fprintf(&b, "note: %d %s\n", n.count, n.text)
		}
	}
	for _, why := range slices.Sorted(maps.Keys(q.Other)) {
		fmt.Fprintf(&b, "note: %d packets without ADS: %s\n", q.Other[why], output.Safe(why))
	}
	return b.String()
}

func newCaptureSummaryCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "summary <file>",
		Short: "Print who asked what, how long it took and what failed",
		Long: `Print the requests of each client to each device with their number, errors and response
times, the subscriptions, and what is missing in the recording.

The times are from the request to its answer, where the recording was made: the network can
be in them. A request without an answer is not lost for certain: the answer can have come
after the recording. Traffic in TLS stays closed.`,
		Example: "  adsctl capture summary problem.pcapng",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			r, err := openCapture(a, args[0])
			if err != nil {
				return err
			}
			out := struct {
				Start         string                `json:"start,omitempty"`
				End           string                `json:"end,omitempty"`
				Traffic       []captureTraffic      `json:"traffic"`
				Subscriptions []captureSubscription `json:"subscriptions"`
				Datagrams     int                   `json:"datagrams"`
				Logins        []int                 `json:"loginFrames"`
				Quality       captureQuality        `json:"quality"`
			}{Traffic: []captureTraffic{}, Subscriptions: []captureSubscription{}, Datagrams: r.Datagrams, Logins: append([]int{}, r.Logins...), Quality: captureQuality(r.Quality)}
			head := [][]string{{"Packets", fmt.Sprintf("%d, with %d messages of ADS and %d datagrams of the discovery", r.Quality.Packets, r.Quality.Messages, r.Datagrams)}}
			if !r.Start.IsZero() {
				out.Start, out.End = timeOf(r.Start), timeOf(r.End)
				head = append(head, []string{"Time", out.Start + ", " + r.End.Sub(r.Start).String()})
			}
			text := output.Table(head)
			rows := [][]string{{"CLIENT", "DEVICE", "REQUEST", "COUNT", "FAILED", "MEDIAN", "P95", "MAX"}}
			for _, t := range r.Traffic() {
				out.Traffic = append(out.Traffic, captureTraffic{t.Client.String(), t.Device.String(), t.Operation(), t.Command, t.Group, t.Requests, t.Answers, t.Errors, t.Sent, t.Received, newCaptureTimes(t.Times)})
				rows = append(rows, append([]string{t.Client.String(), t.Device.String(), t.Operation(), fmt.Sprint(max(t.Requests, t.Answers)), fmt.Sprint(t.Errors)}, tookCells(t.Times)...))
			}
			if len(rows) > 1 {
				text += "\n" + output.Table(rows)
			}
			rows = [][]string{{"SUBSCRIPTION", "CLIENT", "DEVICE", "CYCLE", "SAMPLES", "BYTES"}}
			for _, s := range r.Subscriptions {
				x := captureSubscription{Client: s.Client.String(), Device: s.Device.String(), Handle: s.Handle, Requested: s.Requested, Name: s.Name, Group: s.Group, Offset: s.Offset, Frame: s.Frame, Samples: s.Samples, Bytes: s.Bytes, Ended: s.Ended}
				what := "handle " + fmt.Sprint(s.Handle) + ", from before"
				if s.Requested {
					x.Cycle, what = s.Cycle.String(), placeName(s.Name, s.Group, s.Offset)
				}
				out.Subscriptions = append(out.Subscriptions, x)
				rows = append(rows, []string{what, x.Client, x.Device, x.Cycle, fmt.Sprint(s.Samples), fmt.Sprint(s.Bytes)})
			}
			if len(rows) > 1 {
				text += "\n" + output.Table(rows)
			}
			if notes := out.Quality.notes(); notes != "" {
				text += "\n" + notes
			}
			return a.result("capture summary", text, out)
		},
	}
}

func tookCells(t capture.Times) []string {
	if t.Count == 0 {
		return []string{"-", "-", "-"}
	}
	p95 := "-"
	if t.Count >= 20 {
		p95 = t.P95.String()
	}
	return []string{t.Median.String(), p95, t.Max.String()}
}

func placeName(name string, group, offset uint32) string {
	if name != "" {
		return output.Safe(name)
	}
	return fmt.Sprintf("%#x:%#x", group, offset)
}

type captureItem struct {
	Name   string      `json:"name,omitempty"`
	Group  uint32      `json:"indexGroup"`
	Offset uint32      `json:"indexOffset"`
	Error  *errs.Error `json:"error,omitempty"`
}

type captureExchange struct {
	Frame       int           `json:"frame,omitempty"`
	AnswerFrame int           `json:"answerFrame,omitempty"`
	Time        string        `json:"time"`
	Took        *int64        `json:"tookMicroseconds,omitempty"`
	Client      string        `json:"client"`
	Device      string        `json:"device"`
	ClientIP    string        `json:"clientIp,omitempty"`
	DeviceIP    string        `json:"deviceIp,omitempty"`
	Connection  int           `json:"connection"`
	Operation   string        `json:"operation"`
	Command     uint16        `json:"command"`
	Group       uint32        `json:"indexGroup"`
	Offset      uint32        `json:"indexOffset"`
	Name        string        `json:"name,omitempty"`
	Sent        int           `json:"sentBytes"`
	Received    int           `json:"receivedBytes"`
	Error       *errs.Error   `json:"error,omitempty"`
	Items       []captureItem `json:"items,omitempty"`
	RequestHex  string        `json:"requestHex,omitempty"`
	AnswerHex   string        `json:"answerHex,omitempty"`
}

func adsError(c adscodec.ReturnCode) *errs.Error {
	if c == adscodec.CodeOK {
		return nil
	}
	e := *errs.Classify(c)
	e.Hint = "" // it is about a device that one is connected to
	return &e
}

func newCaptureExchange(e *capture.Exchange, values bool) (captureExchange, string) {
	x := captureExchange{Frame: e.Frame, AnswerFrame: e.AnswerFrame, Time: timeOf(e.Time), Client: e.Client.String(), Device: e.Device.String(), Connection: e.Connection,
		Operation: e.Operation(), Command: e.Command, Group: e.Group, Offset: e.Offset, Name: e.Name, Sent: e.Sent, Received: e.Received, Error: adsError(e.Code)}
	if e.ClientIP.IsValid() {
		x.ClientIP, x.DeviceIP = e.ClientIP.String(), e.DeviceIP.String()
	}
	took := "no answer"
	switch {
	case e.Answered():
		n := e.Took.Microseconds()
		x.Took, took = &n, e.Took.String()
	case e.Frame == 0:
		took = "no request"
	}
	line := fmt.Sprintf("%d %s %s > %s %s", cmp.Or(e.Frame, e.AnswerFrame), x.Time, x.Client, x.Device, x.Operation)
	if e.Name != "" {
		line += " " + output.Safe(e.Name)
	} else if e.Offset != 0 && len(e.Items) == 0 {
		line += fmt.Sprintf(" offset %#x", e.Offset)
	}
	line += ": " + took
	if e.Code != adscodec.CodeOK {
		line += ", " + output.Safe(e.Code.Error())
	}
	for _, i := range e.Items {
		x.Items = append(x.Items, captureItem{i.Name, i.Group, i.Offset, adsError(i.Code)})
		if i.Code != adscodec.CodeOK {
			line += fmt.Sprintf("\n  %s: %s", placeName(i.Name, i.Group, i.Offset), output.Safe(i.Code.Error()))
		}
	}
	if values {
		x.RequestHex, x.AnswerHex = hex.EncodeToString(e.Request), hex.EncodeToString(e.Answer)
		line += "\n  sent     " + x.RequestHex + "\n  received " + x.AnswerHex
	}
	return x, line
}

func newCaptureListCmd(a *app) *cobra.Command {
	var failed, unanswered, values bool
	var slower time.Duration
	var name string
	var count uint64
	cmd := &cobra.Command{
		Use:   "list <file>",
		Short: "Print each request with its answer",
		Long: `Print a line for each request of a recording: the number of its packet, as in Wireshark, the
time, the client and the device, what it asked for, how long the answer took, and the error.
A handle has the name of its variable, when the request for it is in the recording.

With several of --failed, --unanswered and --slower, a request that fits one of them is
printed. Values are left out: --values prints the bytes, which are data of the plant.`,
		Example: `  adsctl capture list problem.pcapng --failed
  adsctl capture list problem.pcapng --slower 100ms --name Main.speed`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if slower < 0 {
				return errs.New(errs.Usage, "usage", "--slower must not be negative")
			}
			part := strings.ToLower(name)
			fits := func(name string) bool { return strings.Contains(strings.ToLower(name), part) }
			r, err := openCapture(a, args[0])
			if err != nil {
				return err
			}
			some := failed || unanswered || cmd.Flags().Changed("slower")
			printed := uint64(0)
			for i := range r.Exchanges {
				e := &r.Exchanges[i]
				wanted := !some || failed && e.Failed() || unanswered && e.AnswerFrame == 0 || cmd.Flags().Changed("slower") && e.Answered() && e.Took > slower
				if !wanted || !fits(e.Name) && !slices.ContainsFunc(e.Items, func(i capture.Item) bool { return fits(i.Name) }) {
					continue
				}
				if count > 0 && printed == count {
					break
				}
				printed++
				x, line := newCaptureExchange(e, values)
				if err := a.record("exchange", line, x); err != nil {
					return err
				}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&failed, "failed", false, "Only requests that the device refused, or a part of them")
	f.BoolVar(&unanswered, "unanswered", false, "Only requests without an answer in the recording")
	f.DurationVar(&slower, "slower", 0, "Only answers that took longer than this `time`")
	f.StringVar(&name, "name", "", "Only variables with this `text` in their name, in any case")
	f.Uint64VarP(&count, "count", "n", 0, "End after this many requests")
	f.BoolVar(&values, "values", false, "Print the bytes of requests and answers, too")
	return cmd
}
