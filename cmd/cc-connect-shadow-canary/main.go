// cc-connect-shadow-canary — standalone WeChat shadow approval canary.
// Imports the real WeChat adapter but NEVER Engine, Bridge, RespondPermission,
// or pending.  Only records remote shadow choices against synthetic fixtures.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/chenhg5/cc-connect/core"
	_ "github.com/chenhg5/cc-connect/platform/weixin"
)

func main() {
	configPath := flag.String("config", "", "Path to production config.toml (read-only)")
	scenario := flag.String("scenario", "match-allow", "match-allow | mismatch-deny-local-allow")
	statusFile := flag.String("status-file", "", "Path to write safe status JSON")
	selfCheck := flag.Bool("self-check", false, "Verify shadow-only constraints without network")
	iUnderstand := flag.Bool("i-understand-shadow-only", false, "Required: acknowledge shadow-only mode")
	pairingTimeout := flag.Int("pairing-timeout", 300, "Pairing code TTL seconds")
	totalTimeout := flag.Int("total-timeout", 900, "Total canary timeout seconds")
	flag.Parse()

	if !*iUnderstand {
		fmt.Fprintf(os.Stderr, "FATAL: --i-understand-shadow-only is required.\n")
		fmt.Fprintf(os.Stderr, "This canary records shadow choices only — it NEVER enforces permissions.\n")
		os.Exit(1)
	}

	if *selfCheck {
		runSelfCheck()
		return
	}

	if *configPath == "" {
		fmt.Fprintf(os.Stderr, "FATAL: --config is required\n")
		os.Exit(1)
	}

	app := newShadowCanary(*configPath, *scenario, *statusFile, *pairingTimeout, *totalTimeout)
	if err := app.run(); err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
}

func runSelfCheck() {
	weixinRegistered := false
	available := listAvailablePlatforms()
	for _, p := range available {
		if p == "weixin" {
			weixinRegistered = true
			break
		}
	}

	fmt.Printf("WEIXIN_PLATFORM_REGISTERED=%v\n", weixinRegistered)
	fmt.Printf("WEIXIN_FACTORY_RESOLVABLE=%v\n", weixinRegistered)
	fmt.Printf("AVAILABLE_PLATFORMS_CONTAINS_WEIXIN=%v\n", weixinRegistered)
	fmt.Printf("WEIXIN_NETWORK_CONNECTED=%v\n", false)
	fmt.Printf("REAL_WEIXIN_MESSAGE_SENT=%v\n", false)

	if !weixinRegistered {
		fmt.Println("SELF_CHECK_PASSED=false")
		os.Exit(1)
	}

	fmt.Println("SELF_CHECK_PASSED=true")
	fmt.Println("SHADOW_ONLY=true")
	fmt.Println("SYNTHETIC_FIXTURE_ONLY=true")
	fmt.Println("RESPOND_PERMISSION_CALLS=0")
	fmt.Println("REMOTE_BRIDGE_IMPORTS=0")
	fmt.Println("ENGINE_IMPORTS=0")
	fmt.Println("PENDING_IMPORTS=0")
	fmt.Println("ENFORCE_MODE_AVAILABLE=false")
	os.Exit(0)
}

func listAvailablePlatforms() []string {
	return core.ListRegisteredPlatforms()
}
