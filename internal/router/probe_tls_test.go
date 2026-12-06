package router

import (
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
)

func TestBuildProbeTLSCommand(t *testing.T) {
	cmd := BuildProbeTLSCommand(ProbeTLSOptions{
		Host:        "example.com",
		Port:        443,
		SNI:         "cdn.example.com",
		Fingerprint: "firefox",
		HTTPGet:     "/generate_204",
		RoutingMark: "0x04000000",
		TimeoutMs:   4500,
	})

	for _, want := range []string{
		"tachyon-core probe-tls 'example.com:443'",
		"--port 443",
		"--sni 'cdn.example.com'",
		"--fingerprint 'firefox'",
		"--http-get '/generate_204'",
		"--routing-mark '0x04000000'",
		"--timeout-ms 4500",
		"--format json",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("expected command %q to contain %q", cmd, want)
		}
	}
}

func TestParseProbeTLSReport_AndEndpoint(t *testing.T) {
	raw := `warning: ignored
{
  "ok": true,
  "target": "example.com",
  "connect_host": "example.com",
  "port": 443,
  "sni": "cdn.example.com",
  "fingerprint": "chrome",
  "tcp_ms": 14,
  "tls_ms": 38,
  "total_ms": 52,
  "tls_version": "TLSv1.3",
  "alpn": "h2",
  "http_status": 200,
  "bytes_read": 512,
  "error": null
}`
	rep, err := ParseProbeTLSReport(raw)
	if err != nil {
		t.Fatalf("ParseProbeTLSReport failed: %v", err)
	}
	if !rep.OK || rep.SNI != "cdn.example.com" || rep.TotalMs != 52 || rep.HTTPStatus == nil || *rep.HTTPStatus != 200 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	var captured string
	mockExec := func(_ *gossh.Client, cmd string) (string, error) {
		captured = cmd
		return raw, nil
	}
	epRep, err := ProbeTLSEndpoint(nil, mockExec, ProbeTLSOptions{
		Host:        "example.com",
		Port:        443,
		SNI:         "cdn.example.com",
		Fingerprint: "chrome",
		RoutingMark: "0x10000000",
		HTTPGet:     "/",
	})
	if err != nil {
		t.Fatalf("ProbeTLSEndpoint failed: %v", err)
	}
	if !epRep.OK || !strings.Contains(captured, "--routing-mark '0x10000000'") {
		t.Errorf("unexpected endpoint result or command: rep=%+v cmd=%s", epRep, captured)
	}
}
