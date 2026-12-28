// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

func TestRouteSwitch(t *testing.T) {
	t.Parallel()
	type change struct {
		route string
		to    adscodec.RouteSwitch
	}
	var mu sync.Mutex
	var got []change
	conn := systemDevice(t, func(s *server.Server) error {
		return s.ServeRoutes(server.RouteService{Switch: func(_ context.Context, route string, to adscodec.RouteSwitch) error {
			if route == "MQTT:none" {
				return adscodec.CodeNotFound
			}
			mu.Lock()
			defer mu.Unlock()
			got = append(got, change{route, to})
			return nil
		}})
	})
	for _, c := range []textCase{
		{0, "accepted that the route MQTT:broker.example:Line1 is disabled", []string{"disable", "broker.example", "--topic", "Line1", "--yes"}},
		{0, "accepted that the route MQTT:MyBroker is enabled", []string{"enable", "MyBroker", "--yes"}},
		{0, `"temporary": true`, []string{"disable", "MyBroker", "--yes", "--temporary", "--format", "json"}},
		{0, `"route": "MQTT:MyBroker"`, []string{"enable", "MyBroker", "--yes", "--temporary", "--format", "json"}},
		{errs.ExitUsage, "--yes", []string{"disable", "MyBroker"}},
		{errs.ExitInvalidInput, "the broker is empty", []string{"disable", "", "--yes"}},
		{errs.ExitProtocol, "refused", []string{"disable", "none", "--yes", "--format", "json"}},
	} {
		if code, out, errOut := run(t, append(append([]string{"route"}, c.args...), conn...)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d, %s%s; want %d with %s", c.args, code, out, errOut, c.code, c.want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []change{{"MQTT:broker.example:Line1", adscodec.RouteDisable}, {"MQTT:MyBroker", adscodec.RouteEnable},
		{"MQTT:MyBroker", adscodec.RouteDisableTemporary}, {"MQTT:MyBroker", adscodec.RouteEnableTemporary}}; !slices.Equal(got, want) {
		t.Errorf("the device got %v, want %v", got, want)
	}
}
