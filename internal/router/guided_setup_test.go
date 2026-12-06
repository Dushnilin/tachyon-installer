package router

import (
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
)

func TestRunGuidedSetup_Success(t *testing.T) {
	mockExec := func(_ *gossh.Client, cmd string) (string, error) {
		if strings.Contains(cmd, "uci add_list dhcp.@dnsmasq[0].server") {
			return "", nil
		}
		if strings.Contains(cmd, "tachyon.settings.dpi_profile") {
			return "", nil
		}
		if strings.Contains(cmd, "99-tachyon-tune.conf") {
			return "BBR_OK", nil
		}
		if strings.Contains(cmd, "PROBE:") {
			return "PROBE:YouTube 200 0.03\nPROBE:Discord 200 0.04\n", nil
		}
		return "OK", nil
	}

	plan := GuidedSetupPlan{
		Mode: ModeStandaloneDPI,
		ChosenDNS: DNSResolver{
			ID:        "cloudflare",
			Name:      "Cloudflare DNS",
			PrimaryIP: "1.1.1.1",
			LatencyMs: 14,
		},
		ChosenStrategy: DPIStrategy{
			ID:      "fakesplit_diso",
			Name:    "FakeSplit + Disorder",
			TCPArgs: "--filter-tcp=443 --lua-desync=fakedsplit",
		},
		SelectedEngine: "tachyon-core",
		EnableTune:     true,
	}

	progressCalls := 0
	res, err := RunGuidedSetup(nil, mockExec, plan, func(title string, frac float64) {
		progressCalls++
	})

	if err != nil {
		t.Fatalf("unexpected error from RunGuidedSetup: %v", err)
	}

	if progressCalls < 4 {
		t.Errorf("expected at least 4 progress updates, got %d", progressCalls)
	}

	if !res.DNSApplied {
		t.Errorf("expected DNS to be applied")
	}

	if !res.StrategyApplied {
		t.Errorf("expected strategy to be applied")
	}

	if !res.NetworkTuned {
		t.Errorf("expected network to be tuned")
	}

	if !res.OverallSuccess {
		t.Errorf("expected overall success to be true")
	}

	if !strings.Contains(res.SummaryMessage, "Cloudflare DNS") {
		t.Errorf("summary missing DNS name: %s", res.SummaryMessage)
	}
}

func TestRunGuidedSetup_TunnelWithSubscription(t *testing.T) {
	var savedSub bool
	mockExec := func(_ *gossh.Client, cmd string) (string, error) {
		if strings.Contains(cmd, "subscription_update") || strings.Contains(cmd, "community_lists") {
			savedSub = true
		}
		if strings.Contains(cmd, "PROBE:") {
			return "PROBE:YouTube 200 0.05\nPROBE:Discord 200 0.06\n", nil
		}
		return "OK", nil
	}

	plan := GuidedSetupPlan{
		Mode: ModeTunnel,
		ChosenDNS: DNSResolver{
			ID:        "cloudflare",
			Name:      "Cloudflare DNS",
			PrimaryIP: "1.1.1.1",
			LatencyMs: 14,
		},
		SubscriptionURL: "vless://user@1.1.1.1:443?type=tcp#Node",
		SelectedEngine:  "tachyon-core",
		EnableTune:      true,
	}

	res, err := RunGuidedSetup(nil, mockExec, plan, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !savedSub {
		t.Errorf("expected subscription to be saved and updated")
	}
	if !res.OverallSuccess {
		t.Errorf("expected overall success to be true")
	}
	if !strings.Contains(res.SummaryMessage, "VLESS Туннель активен") {
		t.Errorf("expected summary to mention VLESS tunnel: %s", res.SummaryMessage)
	}
}

func TestRunGuidedSetup_UsesCoreSubscriptionBenchmark(t *testing.T) {
	mockExec := func(_ *gossh.Client, cmd string) (string, error) {
		if strings.Contains(cmd, "subscription benchmark") {
			return `{"probe_url":"http://www.gstatic.com/generate_204","rounds":2,"timeout_ms":3500,"concurrency":4,"total_nodes":3,"live_nodes":2,"failed_nodes":1,"recommended_primary":"NL-Amsterdam","recommended_order":["NL-Amsterdam","DE-Berlin"],"nodes":[{"tag":"NL-Amsterdam","protocol":"vless","transport":"tcp","cipher":"reality","server":"198.51.100.5:443","status":"ok","ok_rounds":2,"total_rounds":2,"p50_ms":29,"hw_fit":"optimal"}]}`, nil
		}
		if strings.Contains(cmd, "PROBE:") {
			return "PROBE:YouTube 200 0.04\n", nil
		}
		return "OK", nil
	}

	plan := GuidedSetupPlan{
		Mode:            ModeTunnel,
		ChosenDNS:       DNSResolver{ID: "cf", Name: "Cloudflare", PrimaryIP: "1.1.1.1", LatencyMs: 12},
		SubscriptionURL: "https://example.com/sub",
		SelectedEngine:  "tachyon-core",
	}

	res, err := RunGuidedSetup(nil, mockExec, plan, nil)
	if err != nil {
		t.Fatalf("RunGuidedSetup failed: %v", err)
	}
	if res.RecommendedNode != "NL-Amsterdam" || res.RecommendedNodeLatencyMs != 29 || res.LiveNodes != 2 || res.TotalNodes != 3 {
		t.Fatalf("unexpected guided benchmark fields: %+v", res)
	}
	if !strings.Contains(res.SummaryMessage, "NL-Amsterdam") {
		t.Errorf("expected SummaryMessage to mention recommended node, got %q", res.SummaryMessage)
	}
}
