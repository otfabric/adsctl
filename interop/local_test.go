//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testLocalRouter runs adsctl on the machine of Beckhoff's .NET router: in a container
// with its network, and with the directory of its socket.
func testLocalRouter(t *testing.T, net string) {
	bin := build(t, "adsctl", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", image("beckhoff-dotnet")))
	const socket = "/run/ads-interop/ams.sock"
	for channel, c := range map[string]struct {
		ip, router string
		server     []string
	}{
		"tcp":  {"72", "127.0.0.1:48900", nil},
		"unix": {"73", "unix:" + socket, []string{"--local-socket", socket}},
	} {
		t.Run(channel, func(t *testing.T) {
			t.Parallel()
			volume := net + "-" + channel
			docker(t, "volume", "create", volume)
			t.Cleanup(func() { docker(t, "volume", "rm", volume) })
			share := []string{"-v", volume + ":/run/ads-interop"}
			docker(t, append(append([]string{"run", "--rm"}, share...), image("beckhoff-dotnet"), "version")...) // its user owns the directory then
			args := append([]string{"--network", net, "--ip", subnet + c.ip}, share...)
			id := container(t, append(append(args, image("beckhoff-dotnet"), "server"), c.server...)...)
			eventually(t, "the server is ready", func() bool { return strings.Contains(docker(t, "logs", id), `"ready"`) })
			for _, s := range []struct {
				want string
				args []string
			}{
				{"Source         192.0.2.10.1.1:", []string{"info"}},
				{"wrote Main.watched = 258", []string{"write", "Main.watched", "258", "--yes"}},
				{"Main.watched = 258 (INT)", []string{"read", "Main.watched"}},
				{"Main.watched = 258", []string{"watch", "Main.watched", "--count", "1", "--compat", "dotnet-notification-length"}},
			} {
				args := []string{"run", "--rm", "--network", "container:" + id, "--volumes-from", id, "-v", filepath.Dir(bin) + ":/srv:ro", "--entrypoint", "/srv/adsctl", image("beckhoff-dotnet")}
				args = append(append(args, s.args...), "--local-router="+c.router, "-t", "192.0.2.10.1.1:25000")
				if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil || !strings.Contains(string(out), s.want) {
					t.Errorf("%v: %v, %s; want %q", s.args, err, out, s.want)
				}
			}
		})
	}
}
