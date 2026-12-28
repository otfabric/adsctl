// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/secure"

	"github.com/otfabric/adsctl/internal/errs"
)

// maxPEM bounds a file with certificates.
const maxPEM = 1 << 20

// tlsFlags are the flags for Secure ADS that a client and the simulator have in common.
type tlsFlags struct {
	cert, key, ca  string
	legacy, only13 bool

	inFile    bool              // the settings are from --config, and not flags
	set       *pflag.FlagSet    // which has them
	variables map[string]string // by the name of the flag
}

// flags adds them. other is who is at the other end. lookup gives the default from an
// environment variable, or is nil.
func (f *tlsFlags) flags(cmd *cobra.Command, other string, lookup func(name, def string) string) {
	p := cmd.PersistentFlags()
	f.set, f.variables = p, map[string]string{}
	file := func(v *string, name, variable, usage string) {
		def := ""
		if lookup != nil {
			def, usage = lookup(variable, ""), usage+" (env "+variable+")"
			f.variables[name] = variable
		}
		p.StringVar(v, name, def, usage)
	}
	file(&f.cert, "tls-cert", "ADSCTL_TLS_CERT", "Use Secure ADS (experimental), with the certificate in this PEM `file`")
	file(&f.key, "tls-key", "ADSCTL_TLS_KEY", "PEM `file` with the key of --tls-cert, when that has none")
	file(&f.ca, "tls-ca", "ADSCTL_TLS_CA", "PEM `file` with the CA that signed the certificate of "+other)
	p.BoolVar(&f.legacy, "tls-allow-legacy-common-name", false, "With --tls-ca, take the common name of a certificate without alternative names")
	p.BoolVar(&f.only13, "tls13-only", false, "Refuse TLS 1.2")
}

// wanted tells whether to use TLS. Every flag that was given and every variable that is
// set asks for it, whatever the value: one that is empty, as from a script in which
// something is missing, is an error and not a reason to go on in clear.
func (f *tlsFlags) wanted() (bool, error) {
	var wanted bool
	var err error
	f.set.VisitAll(func(p *pflag.Flag) {
		name, given := "--"+p.Name, p.Changed
		if variable := f.variables[p.Name]; !given && variable != "" {
			name = variable
			_, given = os.LookupEnv(variable)
		}
		if !given || !strings.HasPrefix(p.Name, "tls") {
			return
		}
		wanted = true
		if v := p.Value.String(); err == nil && (v == "" || v == "[]") {
			err = errs.New(errs.Usage, "usage", "%s is empty: nothing is sent without TLS instead", name)
		}
	})
	if err == nil && wanted && f.cert == "" {
		err = errs.New(errs.Usage, "usage", "--tls-cert is needed with the other flags and variables for TLS")
	}
	return wanted, err
}

// named is what the user calls a setting.
func (f *tlsFlags) named(setting string) string {
	if f.inFile {
		return "tls " + setting
	}
	return "--tls-" + setting
}

// load reads the files. The pool is nil without --tls-ca.
func (f *tlsFlags) load() (own tls.Certificate, roots *x509.CertPool, err error) {
	cert, err := readPEM(f.named("cert"), f.cert)
	if err != nil {
		return own, nil, err
	}
	key := cert
	if f.key != "" {
		if key, err = readPEM(f.named("key"), f.key); err != nil {
			return own, nil, err
		}
	}
	if own, err = tls.X509KeyPair(cert, key); err != nil {
		return own, nil, errs.Invalid("%s %s, %s %s: %w", f.named("cert"), f.cert, f.named("key"), cmp.Or(f.key, f.cert), err)
	}
	if f.ca != "" {
		b, err := readPEM(f.named("ca"), f.ca)
		if err != nil {
			return own, nil, err
		}
		if roots = x509.NewCertPool(); !roots.AppendCertsFromPEM(b) {
			return own, nil, errs.Invalid("%s %s: no certificate in it", f.named("ca"), f.ca)
		}
	}
	return own, roots, nil
}

func readPEM(flag, name string) ([]byte, error) {
	f, err := openNamed(name)
	if err != nil {
		return nil, errs.Invalid("%s: %w", flag, err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxPEM+1))
	if err != nil {
		return nil, errs.Invalid("%s: %w", flag, err)
	}
	if len(b) > maxPEM {
		return nil, errs.Invalid("%s %s: more than %d bytes", flag, name, maxPEM)
	}
	return b, nil
}

// clientTLS are the flags of a command that connects.
type clientTLS struct {
	tlsFlags
	fingerprints []string
	name         string
}

func (f *clientTLS) flags(cmd *cobra.Command) {
	f.tlsFlags.flags(cmd, "the router", env)
	var def []string
	if v := env("ADSCTL_TLS_FINGERPRINT", ""); v != "" {
		def = strings.Split(v, ",")
	}
	p := cmd.PersistentFlags()
	f.variables["tls-fingerprint"] = "ADSCTL_TLS_FINGERPRINT"
	p.StringSliceVar(&f.fingerprints, "tls-fingerprint", def, "SHA-256 `fingerprint` of the certificate of the router, instead of --tls-ca; repeatable (env ADSCTL_TLS_FINGERPRINT)")
	p.StringVar(&f.name, "tls-name", "", "With --tls-ca, the `name` that the certificate of the router has; the one in --host by default")
	for _, n := range []string{"tls-fingerprint", "tls-name"} {
		_ = cmd.RegisterFlagCompletionFunc(n, cobra.NoFileCompletions)
	}
}

// settings returns nil when nothing asks for TLS.
func (f *clientTLS) settings() (*secure.Client, error) {
	if wanted, err := f.wanted(); err != nil || !wanted {
		return nil, err
	}
	return f.client()
}

func (f *clientTLS) client() (*secure.Client, error) {
	if f.cert == "" { // only in a file
		return nil, errs.Invalid("%s is needed", f.named("cert"))
	}
	if (f.ca == "") == (len(f.fingerprints) == 0) {
		return nil, errs.New(errs.Usage, "usage", "%s needs either %s or %s, to know the router", f.named("cert"), f.named("fingerprint"), f.named("ca"))
	}
	if f.ca == "" && (f.name != "" || f.legacy) {
		return nil, errs.New(errs.Usage, "usage", "%s and %s are for %s", f.named("name"), f.named("allow-legacy-common-name"), f.named("ca"))
	}
	s := &secure.Client{Name: f.name, AllowLegacyCommonName: f.legacy, TLS13Only: f.only13}
	for _, v := range f.fingerprints {
		p, err := secure.ParseFingerprint(v)
		if err != nil {
			return nil, errs.Invalid("%s %q: %w", f.named("fingerprint"), v, err)
		}
		s.Fingerprints = append(s.Fingerprints, p)
	}
	var err error
	s.Certificate, s.Roots, err = f.load()
	return s, err
}

// serverTLS are the flags of serve.
type serverTLS struct {
	tlsFlags
	peers []string
}

func (f *serverTLS) flags(cmd *cobra.Command) {
	f.tlsFlags.flags(cmd, "the clients", nil)
	cmd.PersistentFlags().StringArrayVar(&f.peers, "tls-peer", nil, "Certificate of a client, `netid=fingerprint`, or netid=name with --tls-ca; repeatable")
	_ = cmd.RegisterFlagCompletionFunc("tls-peer", cobra.NoFileCompletions)
}

// settings returns nil when nothing asks for TLS.
func (f *serverTLS) settings(id ams.NetID) (*secure.Server, error) {
	if wanted, err := f.wanted(); err != nil || !wanted {
		return nil, err
	}
	if len(f.peers) == 0 {
		return nil, errs.New(errs.Usage, "usage", "nobody could connect: name the certificates of the clients with --tls-peer")
	}
	if f.ca == "" && f.legacy {
		return nil, errs.New(errs.Usage, "usage", "--tls-allow-legacy-common-name is for --tls-ca")
	}
	s := &secure.Server{NetID: id, AllowLegacyCommonName: f.legacy, TLS13Only: f.only13}
	for _, v := range f.peers {
		client, proof, _ := strings.Cut(v, "=")
		id, err := ams.ParseNetID(client)
		if err != nil {
			return nil, errs.Invalid("--tls-peer %q: %w", v, err)
		}
		if f.ca != "" {
			s.Peers = append(s.Peers, secure.Peer{NetID: id, Name: proof})
			continue
		}
		p, err := secure.ParseFingerprint(proof)
		if err != nil {
			return nil, errs.Invalid("--tls-peer %q: %w", v, err)
		}
		i := slices.IndexFunc(s.Peers, func(p secure.Peer) bool { return p.NetID == id })
		if i < 0 {
			i, s.Peers = len(s.Peers), append(s.Peers, secure.Peer{NetID: id})
		}
		s.Peers[i].Fingerprints = append(s.Peers[i].Fingerprints, p)
	}
	var err error
	s.Certificate, s.Roots, err = f.load()
	return s, err
}

// tlsInfo says how the connection to a router is protected.
type tlsInfo struct {
	Version     string `json:"version"`
	CipherSuite string `json:"cipherSuite"`
	Fingerprint string `json:"fingerprint"`
	RouterNetID string `json:"routerNetId"`
	Hostname    string `json:"hostname"`
}

func newTLSInfo(c secure.Connection) *tlsInfo {
	return &tlsInfo{tls.VersionName(c.Version), tls.CipherSuiteName(c.CipherSuite), c.Fingerprint.String(), c.Router.String(), c.Hostname}
}
