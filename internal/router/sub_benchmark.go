package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
	sshutil "tachyon-installer/internal/ssh"
)

// ResolveNodesFromInput resolves proxy nodes from a file path, an HTTP/HTTPS URL, or raw text/base64.
func ResolveNodesFromInput(ctx context.Context, rawInput string) ([]string, error) {
	rawInput = strings.TrimSpace(rawInput)
	if rawInput == "" {
		return nil, fmt.Errorf("пустой ввод подписки")
	}

	content := rawInput

	// 1. Check if rawInput is a local file
	if fi, err := os.Stat(rawInput); err == nil && !fi.IsDir() {
		data, err := os.ReadFile(rawInput)
		if err != nil {
			return nil, fmt.Errorf("ошибка чтения файла %s: %w", rawInput, err)
		}
		content = strings.TrimSpace(string(data))
	}

	// 2. Check if content is an HTTP/HTTPS URL
	if strings.HasPrefix(content, "http://") || strings.HasPrefix(content, "https://") {
		req, err := http.NewRequestWithContext(ctx, "GET", content, nil)
		if err != nil {
			return nil, fmt.Errorf("ошибка создания запроса к %s: %w", content, err)
		}
		req.Header.Set("User-Agent", "v2rayN/6.23")
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("ошибка загрузки подписки по ссылке: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("сервер подписки вернул статус HTTP %d", resp.StatusCode)
		}
		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
		if err != nil {
			return nil, fmt.Errorf("ошибка чтения ответа подписки: %w", err)
		}
		content = strings.TrimSpace(string(bodyBytes))
	}

	// 3. Analyze content with AnalyzeSubscription
	analysis := AnalyzeSubscription(content)
	if !analysis.Valid || len(analysis.Nodes) == 0 {
		if analysis.ErrorMsg != "" {
			return nil, fmt.Errorf("%s", analysis.ErrorMsg)
		}
		return nil, fmt.Errorf("не удалось обнаружить валидные узлы в подписке")
	}

	return analysis.Nodes, nil
}


// NodeBenchmarkResult holds the latency test result for a proxy node.
type NodeBenchmarkResult struct {
	Name      string   `json:"name"`
	Protocol  string   `json:"protocol"`
	Host      string   `json:"host"`
	Port      int      `json:"port"`
	LatencyMs int64    `json:"latency_ms"`
	Success   bool     `json:"success"`
	RawURI    string   `json:"raw_uri"`
	Error     string   `json:"error,omitempty"`
	Transport string   `json:"transport,omitempty"`
	Cipher    string   `json:"cipher,omitempty"`
	HwFit     string   `json:"hw_fit,omitempty"`
	HwNote    string   `json:"hw_note,omitempty"`
	Score     *float64 `json:"score,omitempty"`
}

// SubBenchmarkOptions configures `tachyon-core subscription benchmark --format json`.
type SubBenchmarkOptions struct {
	ProbeURL    string
	Rounds      int
	TimeoutMs   int
	Concurrency int
}

// CoreSubBenchNode mirrors a single node entry from `tachyon-core subscription benchmark --format json`.
type CoreSubBenchNode struct {
	Tag           string   `json:"tag"`
	Protocol      string   `json:"protocol"`
	Transport     string   `json:"transport"`
	Cipher        string   `json:"cipher"`
	Server        string   `json:"server"`
	Status        string   `json:"status"`
	Error         *string  `json:"error"`
	OkRounds      int      `json:"ok_rounds"`
	TotalRounds   int      `json:"total_rounds"`
	MinMs         *int     `json:"min_ms"`
	P50Ms         *int     `json:"p50_ms"`
	MaxMs         *int     `json:"max_ms"`
	DownloadMbps  *float64 `json:"download_mbps"`
	DownloadBytes uint64   `json:"download_bytes"`
	HwFit         string   `json:"hw_fit"`
	HwNote        *string  `json:"hw_note"`
	Score         *float64 `json:"score"`
}

// CoreSubBenchReport mirrors the JSON report from `tachyon-core subscription benchmark --format json`.
type CoreSubBenchReport struct {
	ProbeURL           string             `json:"probe_url"`
	Rounds             int                `json:"rounds"`
	TimeoutMs          int64              `json:"timeout_ms"`
	Concurrency        int                `json:"concurrency"`
	TotalNodes         int                `json:"total_nodes"`
	LiveNodes          int                `json:"live_nodes"`
	FailedNodes        int                `json:"failed_nodes"`
	RecommendedPrimary *string            `json:"recommended_primary"`
	RecommendedOrder   []string           `json:"recommended_order"`
	Nodes              []CoreSubBenchNode `json:"nodes"`
}

func isRemoteSubInput(s string) bool {
	trimmed := strings.TrimSpace(s)
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return false
	}
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "happ://")
}

func appendSubBenchFlags(args []string, opts SubBenchmarkOptions) []string {
	rounds := opts.Rounds
	if rounds <= 0 {
		rounds = 2
	}
	timeoutMs := opts.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = 3000
	}
	args = append(args, "--rounds", strconv.Itoa(rounds), "--timeout", strconv.Itoa(timeoutMs))
	if opts.Concurrency > 0 {
		args = append(args, "--concurrency", strconv.Itoa(opts.Concurrency))
	}
	if v := strings.TrimSpace(opts.ProbeURL); v != "" {
		args = append(args, "--url", v)
	}
	return append(args, "--format", "json")
}

// BuildSubscriptionBenchmarkCommand constructs a shell command invoking `tachyon-core subscription benchmark --format json`.
func BuildSubscriptionBenchmarkCommand(subInput string, opts SubBenchmarkOptions) string {
	trimmed := strings.TrimSpace(subInput)
	flagArgs := appendSubBenchFlags(nil, opts)
	var quotedFlags []string
	for _, a := range flagArgs {
		if strings.HasPrefix(a, "-") || isNumericString(a) || a == "json" || a == "table" {
			quotedFlags = append(quotedFlags, a)
		} else {
			quotedFlags = append(quotedFlags, shellQuoteSingle(a))
		}
	}
	flagStr := strings.Join(quotedFlags, " ")
	if isRemoteSubInput(trimmed) {
		return fmt.Sprintf("tachyon-core subscription benchmark %s %s 2>/dev/null || true", shellQuoteSingle(trimmed), flagStr)
	}
	return fmt.Sprintf("printf '%%s' %s | tachyon-core subscription benchmark - %s 2>/dev/null || true", shellQuoteSingle(trimmed), flagStr)
}

func isNumericString(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ParseCoreSubBenchReport decodes JSON output produced by `tachyon-core subscription benchmark --format json`.
func ParseCoreSubBenchReport(raw string) (*CoreSubBenchReport, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("subscription benchmark output does not contain JSON")
	}
	var report CoreSubBenchReport
	if err := json.Unmarshal([]byte(raw[start:end+1]), &report); err != nil {
		return nil, fmt.Errorf("decode subscription benchmark JSON: %w", err)
	}
	return &report, nil
}

// CoreReportToBenchmarkResults converts a CoreSubBenchReport into sorted NodeBenchmarkResult entries.
func CoreReportToBenchmarkResults(report *CoreSubBenchReport) []NodeBenchmarkResult {
	if report == nil {
		return nil
	}
	orderIdx := make(map[string]int, len(report.RecommendedOrder))
	for i, tag := range report.RecommendedOrder {
		orderIdx[tag] = i
	}

	results := make([]NodeBenchmarkResult, 0, len(report.Nodes))
	for _, n := range report.Nodes {
		host := n.Server
		port := 0
		if h, pStr, err := net.SplitHostPort(n.Server); err == nil {
			host = h
			port, _ = strconv.Atoi(pStr)
		}
		var latMs int64
		if n.P50Ms != nil {
			latMs = int64(*n.P50Ms)
		} else if n.MinMs != nil {
			latMs = int64(*n.MinMs)
		}
		success := strings.EqualFold(n.Status, "ok") || n.OkRounds > 0
		var errMsg, hwNote string
		if n.Error != nil {
			errMsg = *n.Error
		}
		if n.HwNote != nil {
			hwNote = *n.HwNote
		}
		results = append(results, NodeBenchmarkResult{
			Name:      n.Tag,
			Protocol:  strings.ToUpper(n.Protocol),
			Host:      host,
			Port:      port,
			LatencyMs: latMs,
			Success:   success,
			Error:     errMsg,
			Transport: n.Transport,
			Cipher:    n.Cipher,
			HwFit:     n.HwFit,
			HwNote:    hwNote,
			Score:     n.Score,
		})
	}

	sort.SliceStable(results, func(i, j int) bool {
		oi, hasI := orderIdx[results[i].Name]
		oj, hasJ := orderIdx[results[j].Name]
		if hasI && hasJ && oi != oj {
			return oi < oj
		}
		if hasI != hasJ {
			return hasI
		}
		if results[i].Success != results[j].Success {
			return results[i].Success
		}
		return results[i].LatencyMs < results[j].LatencyMs
	})
	return results
}

func readLocalSubInputIfFile(rawInput string) string {
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" || isRemoteSubInput(trimmed) {
		return trimmed
	}
	if fi, err := os.Stat(trimmed); err == nil && !fi.IsDir() {
		if data, err := os.ReadFile(trimmed); err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	return trimmed
}

func runLocalCoreSubBenchmark(ctx context.Context, subInput string, opts SubBenchmarkOptions) (*CoreSubBenchReport, error) {
	binPath, err := exec.LookPath("tachyon-core")
	if err != nil {
		return nil, err
	}
	payload := readLocalSubInputIfFile(subInput)
	args := []string{"subscription", "benchmark"}
	if isRemoteSubInput(payload) {
		args = append(args, payload)
	} else {
		args = append(args, "-")
	}
	args = appendSubBenchFlags(args, opts)

	cmd := exec.CommandContext(ctx, binPath, args...)
	if !isRemoteSubInput(payload) {
		cmd.Stdin = strings.NewReader(payload)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		return nil, fmt.Errorf("local tachyon-core subscription benchmark: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return ParseCoreSubBenchReport(stdout.String())
}

// BenchmarkSubscriptionOnRouter runs `tachyon-core subscription benchmark --format json` on the router
// (or locally if tachyon-core is in PATH), falling back to host TCP probing when unavailable.
func BenchmarkSubscriptionOnRouter(
	ctx context.Context,
	client *gossh.Client,
	execFn sshutil.ExecFunc,
	subInput string,
	timeout time.Duration,
) (*CoreSubBenchReport, []NodeBenchmarkResult, error) {
	if timeout <= 0 {
		timeout = 3000 * time.Millisecond
	}
	opts := SubBenchmarkOptions{
		Rounds:    2,
		TimeoutMs: int(timeout.Milliseconds()),
	}
	payload := readLocalSubInputIfFile(subInput)
	if payload == "" {
		return nil, nil, fmt.Errorf("пустой ввод подписки")
	}

	if execFn != nil {
		cmd := "if command -v tachyon-core >/dev/null 2>&1; then " + BuildSubscriptionBenchmarkCommand(payload, opts) + "; fi"
		if out, err := execFn(client, cmd); err == nil && strings.TrimSpace(out) != "" {
			if report, parseErr := ParseCoreSubBenchReport(out); parseErr == nil && (report.TotalNodes > 0 || len(report.Nodes) > 0) {
				return report, CoreReportToBenchmarkResults(report), nil
			}
		}
	}

	if report, err := runLocalCoreSubBenchmark(ctx, payload, opts); err == nil && (report.TotalNodes > 0 || len(report.Nodes) > 0) {
		return report, CoreReportToBenchmarkResults(report), nil
	}

	// Fallback: parse URIs and measure TCP handshake latency from the host.
	nodes, err := ResolveNodesFromInput(ctx, payload)
	if err != nil {
		return nil, nil, err
	}
	results := BenchmarkNodes(ctx, nodes, timeout)
	return nil, results, nil
}

// ParseNodeURI extracts hostname, port, protocol, and node label from a proxy URI.
func ParseNodeURI(uriStr string) (name, protocol, host string, port int, err error) {
	u, err := url.Parse(uriStr)
	if err != nil {
		return "", "", "", 0, err
	}

	protocol = strings.ToUpper(u.Scheme)
	name = u.Fragment
	if name != "" {
		if unescaped, errUn := url.PathUnescape(name); errUn == nil {
			name = unescaped
		}
	}

	h := u.Hostname()
	pStr := u.Port()
	if pStr == "" {
		switch u.Scheme {
		case "https":
			pStr = "443"
		case "http":
			pStr = "80"
		default:
			pStr = "443"
		}
	}
	p, _ := strconv.Atoi(pStr)

	if name == "" {
		name = fmt.Sprintf("%s:%d", h, p)
	}

	return name, protocol, h, p, nil
}

// BenchmarkNodes concurrently tests TCP handshake latency to proxy nodes.
func BenchmarkNodes(ctx context.Context, nodeURIs []string, timeout time.Duration) []NodeBenchmarkResult {
	if timeout <= 0 {
		timeout = 2500 * time.Millisecond
	}

	var results []NodeBenchmarkResult
	var mu sync.Mutex
	var wg sync.WaitGroup

	sem := make(chan struct{}, 10) // Limit to 10 concurrent probes

	for _, uri := range nodeURIs {
		uri = strings.TrimSpace(uri)
		if uri == "" {
			continue
		}

		name, proto, host, port, err := ParseNodeURI(uri)
		if err != nil || host == "" || port <= 0 {
			continue
		}

		wg.Add(1)
		go func(n, pr, h string, pt int, raw string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			addr := net.JoinHostPort(h, strconv.Itoa(pt))
			start := time.Now()

			d := net.Dialer{Timeout: timeout}
			conn, dialErr := d.DialContext(ctx, "tcp", addr)
			duration := time.Since(start)

			res := NodeBenchmarkResult{
				Name:      n,
				Protocol:  pr,
				Host:      h,
				Port:      pt,
				RawURI:    raw,
				LatencyMs: duration.Milliseconds(),
			}

			if dialErr == nil {
				res.Success = true
				_ = conn.Close()
			} else {
				res.Success = false
				res.Error = dialErr.Error()
			}

			mu.Lock()
			results = append(results, res)
			mu.Unlock()
		}(name, proto, host, port, uri)
	}

	wg.Wait()

	// Sort: successful nodes first (lowest latency to highest), then failed nodes
	sort.Slice(results, func(i, j int) bool {
		if results[i].Success != results[j].Success {
			return results[i].Success
		}
		return results[i].LatencyMs < results[j].LatencyMs
	})

	return results
}
