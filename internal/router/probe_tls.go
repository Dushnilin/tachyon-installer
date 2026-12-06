package router

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	gossh "golang.org/x/crypto/ssh"
	sshutil "tachyon-installer/internal/ssh"
)

// ProbeTLSOptions configures an invocation of `tachyon-core probe-tls --format json`.
type ProbeTLSOptions struct {
	Host          string
	Port          int
	IP            string
	SNI           string
	Fingerprint   string
	ALPN          string
	TimeoutMs     int
	HTTPGet       string
	RoutingMark   string
	BindInterface string
}

// ProbeTLSReport mirrors the JSON schema returned by `tachyon-core probe-tls --format json`.
type ProbeTLSReport struct {
	OK          bool    `json:"ok"`
	Target      string  `json:"target"`
	ConnectHost string  `json:"connect_host"`
	Port        int     `json:"port"`
	SNI         string  `json:"sni"`
	Fingerprint string  `json:"fingerprint"`
	TCPMs       int64   `json:"tcp_ms"`
	TLSMs       int64   `json:"tls_ms"`
	TotalMs     int64   `json:"total_ms"`
	TLSVersion  *string `json:"tls_version"`
	ALPN        *string `json:"alpn"`
	HTTPStatus  *int    `json:"http_status"`
	BytesRead   int     `json:"bytes_read"`
	Error       *string `json:"error"`
}

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// BuildProbeTLSCommand constructs a POSIX shell command executing `tachyon-core probe-tls --format json`.
func BuildProbeTLSCommand(opts ProbeTLSOptions) string {
	host := strings.TrimSpace(opts.Host)
	target := host
	if opts.Port > 0 && !strings.Contains(host, ":") {
		target = net.JoinHostPort(host, strconv.Itoa(opts.Port))
	} else if opts.Port > 0 && strings.Count(host, ":") > 1 && !strings.HasPrefix(host, "[") {
		target = net.JoinHostPort(host, strconv.Itoa(opts.Port))
	}

	args := []string{"tachyon-core", "probe-tls", shellQuoteSingle(target)}

	if v := strings.TrimSpace(opts.IP); v != "" {
		args = append(args, "--ip", shellQuoteSingle(v))
	}
	if opts.Port > 0 {
		args = append(args, "--port", strconv.Itoa(opts.Port))
	}
	if v := strings.TrimSpace(opts.SNI); v != "" {
		args = append(args, "--sni", shellQuoteSingle(v))
	}
	fp := strings.TrimSpace(opts.Fingerprint)
	if fp == "" {
		fp = "chrome"
	}
	args = append(args, "--fingerprint", shellQuoteSingle(fp))
	if v := strings.TrimSpace(opts.ALPN); v != "" {
		args = append(args, "--alpn", shellQuoteSingle(v))
	}
	if opts.TimeoutMs > 0 {
		args = append(args, "--timeout-ms", strconv.Itoa(opts.TimeoutMs))
	}
	if v := strings.TrimSpace(opts.HTTPGet); v != "" {
		args = append(args, "--http-get", shellQuoteSingle(v))
	}
	if v := strings.TrimSpace(opts.RoutingMark); v != "" {
		args = append(args, "--routing-mark", shellQuoteSingle(v))
	}
	if v := strings.TrimSpace(opts.BindInterface); v != "" {
		args = append(args, "--bind-interface", shellQuoteSingle(v))
	}
	args = append(args, "--format", "json")

	return strings.Join(args, " ") + " 2>/dev/null || true"
}

// ParseProbeTLSReport extracts and parses ProbeTLSReport JSON from command output.
func ParseProbeTLSReport(raw string) (*ProbeTLSReport, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("probe-tls output does not contain JSON")
	}
	var rep ProbeTLSReport
	if err := json.Unmarshal([]byte(raw[start:end+1]), &rep); err != nil {
		return nil, fmt.Errorf("decode probe-tls JSON: %w", err)
	}
	return &rep, nil
}

// ProbeTLSEndpoint executes `tachyon-core probe-tls --format json` on the router via SSH.
func ProbeTLSEndpoint(client *gossh.Client, execFn sshutil.ExecFunc, opts ProbeTLSOptions) (*ProbeTLSReport, error) {
	if execFn == nil {
		return nil, fmt.Errorf("execFn is nil")
	}
	if strings.TrimSpace(opts.Host) == "" {
		return nil, fmt.Errorf("probe-tls target host is empty")
	}
	cmd := "if command -v tachyon-core >/dev/null 2>&1; then " + BuildProbeTLSCommand(opts) + "; fi"
	out, err := execFn(client, cmd)
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, err
	}
	return ParseProbeTLSReport(out)
}

// probeTLSStatusCode derives an HTTP-style status and success boolean from a ProbeTLSReport.
func probeTLSStatusCode(rep *ProbeTLSReport) (statusCode int, success bool) {
	if rep == nil {
		return 0, false
	}
	if rep.HTTPStatus != nil {
		statusCode = *rep.HTTPStatus
		success = statusCode == 200 || statusCode == 204 || (statusCode >= 200 && statusCode < 400 && statusCode != 302)
		return statusCode, success
	}
	if rep.OK {
		return 200, true
	}
	return 0, false
}
