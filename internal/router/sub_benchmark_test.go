package router

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

func TestParseNodeURI(t *testing.T) {
	vlessURI := "vless://12345678-1234-1234-1234-123456789abc@de-fra.example.com:443?security=reality#%F0%9F%87%A9%F0%9F%87%AA%20Frankfurt%2001"
	name, proto, host, port, err := ParseNodeURI(vlessURI)
	if err != nil {
		t.Fatalf("ParseNodeURI failed: %v", err)
	}

	if proto != "VLESS" {
		t.Errorf("expected protocol VLESS, got %s", proto)
	}
	if host != "de-fra.example.com" {
		t.Errorf("expected host de-fra.example.com, got %s", host)
	}
	if port != 443 {
		t.Errorf("expected port 443, got %d", port)
	}
	if name != "🇩🇪 Frankfurt 01" {
		t.Errorf("expected unescaped name '🇩🇪 Frankfurt 01', got %s", name)
	}
}

func TestBenchmarkNodes(t *testing.T) {
	// Start a local mock TCP listener
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start listener: %v", err)
	}
	defer l.Close()

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	mockPort := l.Addr().(*net.TCPAddr).Port
	nodes := []string{
		fmt.Sprintf("vless://uuid@127.0.0.1:%d#LocalMock", mockPort),
		"vless://uuid@192.0.2.1:12345#UnreachableNode", // TEST-NET-1 (non-routable)
	}

	results := BenchmarkNodes(context.Background(), nodes, 500*time.Millisecond)
	if len(results) == 0 {
		t.Fatalf("expected results")
	}

	hasSuccess := false
	for _, r := range results {
		if r.Success && r.Host == "127.0.0.1" {
			hasSuccess = true
			break
		}
	}
	if !hasSuccess {
		t.Errorf("expected local listener to succeed")
	}
}

func TestResolveNodesFromInput(t *testing.T) {
	// 1. Direct vless link
	input := "vless://uuid@example.com:443#DirectNode"
	nodes, err := ResolveNodesFromInput(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}

	// 2. Base64
	b64Input := "dmxlc3M6Ly91dWlkQGV4YW1wbGUuY29tOjQ0MyNEaXJlY3ROb2Rl" // base64 of vless://uuid@example.com:443#DirectNode
	nodesB64, err := ResolveNodesFromInput(context.Background(), b64Input)
	if err != nil {
		t.Fatalf("unexpected error for base64: %v", err)
	}
	if len(nodesB64) != 1 {
		t.Fatalf("expected 1 node from base64, got %d", len(nodesB64))
	}
}

func TestBuildSubscriptionBenchmarkCommand(t *testing.T) {
	urlCmd := BuildSubscriptionBenchmarkCommand("https://sub.example.com/list", SubBenchmarkOptions{
		Rounds:    3,
		TimeoutMs: 4000,
	})
	if !strings.Contains(urlCmd, "tachyon-core subscription benchmark 'https://sub.example.com/list'") ||
		!strings.Contains(urlCmd, "--rounds 3") ||
		!strings.Contains(urlCmd, "--timeout 4000") ||
		!strings.Contains(urlCmd, "--format json") {
		t.Errorf("unexpected URL command: %s", urlCmd)
	}

	rawCmd := BuildSubscriptionBenchmarkCommand("vless://u@1.2.3.4:443#N1", SubBenchmarkOptions{})
	if !strings.Contains(rawCmd, "tachyon-core subscription benchmark - ") || !strings.Contains(rawCmd, "--format json") {
		t.Errorf("unexpected raw payload command: %s", rawCmd)
	}
}

func TestBenchmarkSubscriptionOnRouter_CoreJSON(t *testing.T) {
	mockJSON := `{
  "probe_url": "http://www.gstatic.com/generate_204",
  "rounds": 2,
  "timeout_ms": 3000,
  "concurrency": 4,
  "total_nodes": 2,
  "live_nodes": 2,
  "failed_nodes": 0,
  "recommended_primary": "DE-Frankfurt",
  "recommended_order": ["DE-Frankfurt", "FI-Helsinki"],
  "nodes": [
    {
      "tag": "FI-Helsinki",
      "protocol": "vless",
      "transport": "tcp",
      "cipher": "reality",
      "server": "198.51.100.20:443",
      "status": "ok",
      "error": null,
      "ok_rounds": 2,
      "total_rounds": 2,
      "min_ms": 48,
      "p50_ms": 52,
      "max_ms": 56,
      "download_mbps": null,
      "download_bytes": 0,
      "hw_fit": "good",
      "hw_note": null,
      "score": 52.0
    },
    {
      "tag": "DE-Frankfurt",
      "protocol": "vless",
      "transport": "xhttp",
      "cipher": "reality",
      "server": "198.51.100.10:443",
      "status": "ok",
      "error": null,
      "ok_rounds": 2,
      "total_rounds": 2,
      "min_ms": 31,
      "p50_ms": 34,
      "max_ms": 37,
      "download_mbps": null,
      "download_bytes": 0,
      "hw_fit": "optimal",
      "hw_note": null,
      "score": 34.0
    }
  ]
}`
	mockExec := func(_ *gossh.Client, cmd string) (string, error) {
		if strings.Contains(cmd, "subscription benchmark") {
			return mockJSON, nil
		}
		return "", nil
	}

	rep, results, err := BenchmarkSubscriptionOnRouter(context.Background(), nil, mockExec, "https://sub.example.com/api", 3*time.Second)
	if err != nil {
		t.Fatalf("BenchmarkSubscriptionOnRouter failed: %v", err)
	}
	if rep == nil || rep.RecommendedPrimary == nil || *rep.RecommendedPrimary != "DE-Frankfurt" {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if results[0].Name != "DE-Frankfurt" || results[0].LatencyMs != 34 || results[0].HwFit != "optimal" || results[0].Port != 443 {
		t.Errorf("unexpected top node result: %+v", results[0])
	}
}

