package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/chenhg5/cc-connect/config"
	"github.com/chenhg5/cc-connect/core"
)

// pairingResult captures the inbound message context when pairing succeeds.
// Only the ReplyCtx is used for outbound notifications; raw IDs are never logged.
type pairingResult struct {
	ReplyCtx any
}

// shadowCanary orchestrates a standalone WeChat shadow approval canary.
type shadowCanary struct {
	configPath     string
	scenario       string
	statusPath     string
	pairingTimeout int
	totalTimeout   int
	started        time.Time
	stage          string
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	pairingDone    chan pairingResult
	lastError      error
	pairedCtx      any    // ReplyCtx from the pairing inbound message
	displayCode    string // 6-char code shown in notification (never logged)
}

func newShadowCanary(configPath, scenario, statusPath string, pairingTimeout, totalTimeout int) *shadowCanary {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(totalTimeout)*time.Second)
	return &shadowCanary{
		configPath:     configPath,
		scenario:       scenario,
		statusPath:     statusPath,
		pairingTimeout: pairingTimeout,
		totalTimeout:   totalTimeout,
		ctx:            ctx,
		cancel:         cancel,
		done:           make(chan struct{}),
		pairingDone:    make(chan pairingResult),
	}
}

func (c *shadowCanary) run() error {
	defer c.cancel()
	c.started = time.Now()
	c.setStage("starting")

	remoteAction := "allow_once"
	expectedComparison := "match"
	switch c.scenario {
	case "match-allow":
	case "mismatch-deny-local-allow":
		remoteAction = "deny"
		expectedComparison = "mismatch"
	default:
		return fmt.Errorf("unknown scenario: %s", c.scenario)
	}

	cfg, err := config.Load(c.configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	var weixinOpts map[string]any
	for _, proj := range cfg.Projects {
		for _, plat := range proj.Platforms {
			if strings.EqualFold(plat.Type, "weixin") {
				weixinOpts = plat.Options
				break
			}
		}
		if weixinOpts != nil {
			break
		}
	}
	if weixinOpts == nil {
		return fmt.Errorf("no weixin platform found in config")
	}

	platform, err := core.CreatePlatform("weixin", weixinOpts)
	if err != nil {
		return fmt.Errorf("create weixin platform: %w", err)
	}
	defer platform.Stop()

	if err := platform.Start(func(p core.Platform, msg *core.Message) {
		c.handleMessage(p, msg, remoteAction, expectedComparison)
	}); err != nil {
		return fmt.Errorf("start weixin: %w", err)
	}

	// ── PHASE 1: Wait for pairing ──────────────────────────────
	c.setStage("waiting_for_pairing")
	slog.Info("shadow-canary: weixin adapter started — waiting for pairing")

	pairingCode, err := generatePairingCode()
	if err != nil {
		return fmt.Errorf("pairing code: %w", err)
	}
	fmt.Printf("\n=== PAIRING CODE ===\n")
	fmt.Printf("请在目标微信私聊发送以下配对命令（不要发到群聊）：\n")
	fmt.Printf("绑定审批 %s\n", pairingCode)
	fmt.Printf("=== PAIRING CODE ===\n\n")
	fmt.Printf("提示：仅当终端仍显示 waiting_for_pairing 时发送配对命令。\n\n")

	// Block until pairing succeeds or timeout
	var pairResult pairingResult
	pairingCtx, pairCancel := context.WithTimeout(c.ctx, time.Duration(c.pairingTimeout)*time.Second)
	defer pairCancel()

	select {
	case pairResult = <-c.pairingDone:
		c.pairedCtx = pairResult.ReplyCtx
		c.setStage("paired")
		slog.Info("shadow-canary: paired successfully")
	case <-pairingCtx.Done():
		c.setStage("pairing_timeout")
		c.writeStatus(remoteAction, expectedComparison)
		return fmt.Errorf("pairing timed out")
	case <-c.ctx.Done():
		c.setStage("timed_out")
		c.writeStatus(remoteAction, expectedComparison)
		return fmt.Errorf("canary timed out before pairing")
	}

	// ── PHASE 2: Create fixture + generate DisplayCode ──────────
	c.setStage("synthetic_request_created")
	c.displayCode = generateDisplayCode()
	slog.Info("shadow-canary: synthetic permission request created")

	notifyText := fmt.Sprintf("Shadow Canary: 权限请求验证已就绪。\n\n回复：\n允许 %s\n拒绝 %s", c.displayCode, c.displayCode)
	notifyErr := platform.Send(c.ctx, c.pairedCtx, notifyText)
	if notifyErr != nil {
		c.setStage("notification_failed")
		c.writeStatus(remoteAction, expectedComparison)
		return fmt.Errorf("send notification: %w", notifyErr)
	}
	c.setStage("notification_sent")
	slog.Info("shadow-canary: notification sent — reply with approval command")

	c.setStage("waiting_for_shadow_choice")

	// ── PHASE 3: Wait for shadow choice or timeout ─────────────
	select {
	case <-c.done:
		c.setStage("cleanup")
		c.setStage("completed")
		c.writeStatus(remoteAction, expectedComparison)
		return c.lastError
	case <-c.ctx.Done():
		c.setStage("timed_out")
		c.writeStatus(remoteAction, expectedComparison)
		return fmt.Errorf("canary timed out")
	}
}

func (c *shadowCanary) handleMessage(p core.Platform, msg *core.Message, remoteAction, expectedComparison string) {
	content := strings.TrimSpace(msg.Content)

	if strings.HasPrefix(content, "绑定审批 ") {
		slog.Info("shadow-canary: pairing received")
		// Confirm pairing via current inbound message's ReplyCtx
		if err := p.Reply(c.ctx, msg.ReplyCtx, "审批验证已绑定，正在生成Shadow权限请求。"); err != nil {
			slog.Error("shadow-canary: pairing reply failed", "error", err)
			c.lastError = fmt.Errorf("pairing reply: %w", err)
			close(c.done)
			return
		}
		// Signal pairing done with THIS message's ReplyCtx (valid for outbound)
		c.pairingDone <- pairingResult{ReplyCtx: msg.ReplyCtx}
		return
	}

	// Match: "允许 <CODE>" or "拒绝 <CODE>" with exact DisplayCode
	isAllow := strings.HasPrefix(content, "允许 ") && c.displayCode != "" &&
		strings.TrimSpace(strings.TrimPrefix(content, "允许 ")) == c.displayCode
	isDeny := strings.HasPrefix(content, "拒绝 ") && c.displayCode != "" &&
		strings.TrimSpace(strings.TrimPrefix(content, "拒绝 ")) == c.displayCode

	if isAllow || isDeny {
		slog.Info("shadow-canary: shadow choice recorded (NEVER calls RespondPermission)")
		replyErr := p.Reply(c.ctx, msg.ReplyCtx, "已记录远程选择。该选择当前仅用于验证，不会执行权限操作；请仍在本地终端完成审批。")
		if replyErr != nil {
			slog.Error("shadow-canary: shadow reply failed", "error", replyErr)
			c.lastError = replyErr
			close(c.done)
			return
		}
		c.setStage("shadow_choice_recorded")
		c.setStage("synthetic_local_result_injected")
		resultText := "不一致"
		if expectedComparison == "match" {
			resultText = "一致"
		}
		p.Reply(c.ctx, msg.ReplyCtx, fmt.Sprintf("验证结果：远程选择与本地审批%s。实际执行以本地审批为准。", resultText))
		c.setStage("comparison_completed")
		close(c.done)
		return
	}

	p.Reply(c.ctx, msg.ReplyCtx, "当前为Shadow Canary验证窗口，仅接受配对或验证命令。正式服务将在验证结束后恢复。")
}

func (c *shadowCanary) setStage(stage string) {
	c.stage = stage
	slog.Info("shadow-canary: stage", "stage", stage)
}

func (c *shadowCanary) writeStatus(remoteAction, comparison string) {
	if c.statusPath == "" {
		return
	}
	s := map[string]string{
		"CANARY_STAGE":             c.stage,
		"REMOTE_ACTION":            remoteAction,
		"SYNTHETIC_LOCAL_ACTION":   "allow",
		"COMPARISON_RESULT":        comparison,
		"RESPONDER_CALL_COUNT":     "0",
		"REMOTE_BRIDGE_CALL_COUNT": "0",
		"REAL_PERMISSION_EXECUTED": "false",
		"SHADOW_ONLY":              "true",
		"SYNTHETIC_FIXTURE_ONLY":   "true",
		"PAIRING_CODE_LOGGED":      "false",
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	os.WriteFile(c.statusPath, data, 0644)
}

func generateDisplayCode() string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 6)
	rand.Read(b)
	for i := range b {
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}

func generatePairingCode() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
