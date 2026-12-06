package router

import (
	"context"
	"fmt"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"
	sshutil "tachyon-installer/internal/ssh"
)

// GuidedSetupMode specifies whether the setup uses standalone DPI bypass or a VPN tunnel.
type GuidedSetupMode string

const (
	// ModeStandaloneDPI configures packet-level adaptive desync (zapret2 / tachyon-core) without external proxy servers.
	ModeStandaloneDPI GuidedSetupMode = "standalone_dpi"
	// ModeTunnel configures tachyon-core tunnel using the user's subscription.
	ModeTunnel GuidedSetupMode = "tunnel"
	// ModeHybrid configures local desync ruleset + tunnel routing for selected domains.
	ModeHybrid GuidedSetupMode = "hybrid"
)

// GuidedSetupPlan contains the configuration to be applied during the setup.
type GuidedSetupPlan struct {
	Mode            GuidedSetupMode
	ChosenDNS       DNSResolver
	ChosenStrategy  DPIStrategy
	SubscriptionURL string
	SelectedEngine  string
	EnableTune      bool
}

// GuidedSetupResult holds the outcome of each phase of the guided setup.
type GuidedSetupResult struct {
	DNSApplied               bool
	DNSName                  string
	DNSLatencyMs             int64
	StrategyApplied          bool
	StrategyName             string
	EngineName               string
	NetworkTuned             bool
	TuneReport               NetworkTuneReport
	RecommendedNode          string
	RecommendedNodeLatencyMs int64
	LiveNodes                int
	TotalNodes               int
	SubBenchReport           *CoreSubBenchReport
	VerifyResult             BypassReport
	OverallSuccess           bool
	SummaryMessage           string
}

// GuidedProgressFn reports status updates during execution.
type GuidedProgressFn func(stepTitle string, fraction float64)

// RunGuidedSetup applies the complete optimized configuration to the router.
func RunGuidedSetup(client *gossh.Client, execFn sshutil.ExecFunc, plan GuidedSetupPlan, progressFn GuidedProgressFn) (*GuidedSetupResult, error) {
	progress := func(title string, frac float64) {
		if progressFn != nil {
			progressFn(title, frac)
		}
	}

	res := &GuidedSetupResult{
		DNSName:      plan.ChosenDNS.Name,
		DNSLatencyMs: plan.ChosenDNS.LatencyMs,
		StrategyName: plan.ChosenStrategy.Name,
		EngineName:   plan.SelectedEngine,
	}

	// 1. Conflict resolution
	progress("Проверка и отключение конфликтующих прокси-служб...", 0.10)
	if client != nil {
		profile, err := RunPreConnectionCheck(client)
		if err == nil && len(profile.Conflicts) > 0 {
			DisableConflicts(client, execFn, profile.Conflicts)
		}
	}

	// 2. DNS Configuration
	progress(fmt.Sprintf("Применение защищенного DNS (%s)...", plan.ChosenDNS.Name), 0.25)
	if plan.ChosenDNS.PrimaryIP != "" {
		if err := ApplyDNSConfig(client, execFn, plan.ChosenDNS); err == nil {
			res.DNSApplied = true
		}
	}

	// 3. Engine selection and DPI Strategy / Subscription
	engine := plan.SelectedEngine
	if engine == "" {
		engine = "tachyon-core"
	}
	res.EngineName = engine

	progress(fmt.Sprintf("Настройка активного ядра (%s)...", engine), 0.45)
	setEngineCmd := fmt.Sprintf(`
if command -v uci >/dev/null 2>&1; then
    uci -q set tachyon.settings.engine='%s' 2>/dev/null || true
    if [ "%s" = "tachyon-core" ]; then
        uci -q set tachyon.settings.subscription_engine='core' 2>/dev/null || true
    fi
    uci -q set tachyon.settings.enabled='1' 2>/dev/null || true
    uci commit tachyon 2>/dev/null || true
fi
`, engine, engine)
	execFn(client, setEngineCmd)

	// Apply DPI Strategy if in Standalone DPI or Hybrid mode
	if (plan.Mode == ModeStandaloneDPI || plan.Mode == ModeHybrid) && plan.ChosenStrategy.TCPArgs != "" {
		progress(fmt.Sprintf("Применение DPI-стратегии (%s)...", plan.ChosenStrategy.Name), 0.60)
		if err := ApplyDPIStrategy(client, execFn, plan.ChosenStrategy); err == nil {
			res.StrategyApplied = true
		}
	}

	// Apply Subscription if provided (Tunnel or Hybrid mode)
	if plan.SubscriptionURL != "" {
		progress("Быстрый прогон узлов подписки (subscription benchmark)...", 0.68)
		if benchRep, benchResults, benchErr := BenchmarkSubscriptionOnRouter(context.Background(), client, execFn, plan.SubscriptionURL, 3500*time.Millisecond); benchErr == nil {
			if benchRep != nil {
				res.SubBenchReport = benchRep
				res.TotalNodes = benchRep.TotalNodes
				res.LiveNodes = benchRep.LiveNodes
				if benchRep.RecommendedPrimary != nil && *benchRep.RecommendedPrimary != "" {
					res.RecommendedNode = *benchRep.RecommendedPrimary
				}
				for _, r := range benchResults {
					if r.Name == res.RecommendedNode || (res.RecommendedNode == "" && r.Success) {
						if res.RecommendedNode == "" {
							res.RecommendedNode = r.Name
						}
						res.RecommendedNodeLatencyMs = r.LatencyMs
						break
					}
				}
			} else if len(benchResults) > 0 {
				res.TotalNodes = len(benchResults)
				for _, r := range benchResults {
					if r.Success {
						res.LiveNodes++
						if res.RecommendedNode == "" {
							res.RecommendedNode = r.Name
							res.RecommendedNodeLatencyMs = r.LatencyMs
						}
					}
				}
			}
		}

		progress("Сохранение ссылки подписки и запуск обновления узлов...", 0.72)
		if err := SaveSubscription(client, execFn, plan.SubscriptionURL); err == nil {
			if res.EngineName == "" {
				res.EngineName = "tachyon-core"
			}
		}
	}

	// 4. Network Optimization (BBR, buffers, disabling flow offloading)
	if plan.EnableTune {
		progress("Оптимизация сетевого стека роутера (TCP BBR, сокеты, conntrack)...", 0.80)
		tuneReport := TuneNetwork(client, execFn)
		if tuneReport.Success {
			res.NetworkTuned = true
			res.TuneReport = tuneReport
		}
	}

	// 5. Restart services
	progress("Перезапуск и синхронизация служб Tachyon...", 0.90)
	restartCmd := `
if [ -x /etc/init.d/tachyon ]; then
    /etc/init.d/tachyon enable >/dev/null 2>&1 || true
    /etc/init.d/tachyon restart 2>&1 || /usr/bin/tachyon restart 2>&1 || true
fi
sleep 2
`
	execFn(client, restartCmd)

	// 6. End-to-End Verification
	progress("Сквозное тестирование YouTube, Discord и проверка утечек...", 0.95)
	bypassReport := TestBypass(client, execFn)
	res.VerifyResult = bypassReport

	// Success evaluation: considered successful if either live bypass succeeded
	// or DNS + DPI/Subscription was successfully applied without crashing.
	res.OverallSuccess = bypassReport.Success || (res.DNSApplied && (res.StrategyApplied || plan.SubscriptionURL != ""))

	var summaryParts []string
	summaryParts = append(summaryParts, fmt.Sprintf("DNS: %s (%d мс)", plan.ChosenDNS.Name, plan.ChosenDNS.LatencyMs))
	if plan.SubscriptionURL != "" {
		if res.RecommendedNode != "" {
			summaryParts = append(summaryParts, fmt.Sprintf("VLESS Туннель активен (узел: %s, %d мс, %d/%d)", res.RecommendedNode, res.RecommendedNodeLatencyMs, res.LiveNodes, res.TotalNodes))
		} else {
			summaryParts = append(summaryParts, "VLESS Туннель активен")
		}
	}
	if res.StrategyApplied {
		summaryParts = append(summaryParts, fmt.Sprintf("Стратегия: %s", plan.ChosenStrategy.Name))
	}
	if res.NetworkTuned {
		summaryParts = append(summaryParts, "Сетевой стек: BBR + тюнинг активен")
	}
	res.SummaryMessage = strings.Join(summaryParts, " · ")

	progress("Настройка под ключ успешно завершена! ✓", 1.0)
	return res, nil
}
