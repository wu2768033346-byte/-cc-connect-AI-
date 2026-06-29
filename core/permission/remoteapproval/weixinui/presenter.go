package weixinui

import (
	"fmt"
	"strings"
)

// RenderApprovalNotification produces a safe, single-line text notification
// for a WeChat approval request.  Raw ToolInput, tokens, and controller IDs
// are never included.
func RenderApprovalNotification(pres *ApprovalPresentation) string {
	d := pres.Display
	ttlSec := int(pres.ExpiresAt.Sub(pres.CreatedAt).Seconds())
	if ttlSec < 0 {
		ttlSec = 0
	}

	var b strings.Builder
	b.WriteString("权限请求\n\n")
	fmt.Fprintf(&b, "项目：%s\n", sanitizeLine(d.ProjectDisplayName))
	fmt.Fprintf(&b, "会话：%s\n", sanitizeLine(d.SessionDisplayName))
	fmt.Fprintf(&b, "工具：%s\n", sanitizeLine(d.ToolName))
	fmt.Fprintf(&b, "摘要：%s\n", sanitizeLine(d.Summary))
	fmt.Fprintf(&b, "风险：%s\n", sanitizeLine(string(d.RiskLevel)))
	fmt.Fprintf(&b, "请求码：%s\n", string(pres.DisplayCode))
	fmt.Fprintf(&b, "有效期：%d秒\n", ttlSec)
	b.WriteString("\n回复：\n")
	fmt.Fprintf(&b, "允许 %s\n", string(pres.DisplayCode))
	fmt.Fprintf(&b, "拒绝 %s", string(pres.DisplayCode))

	result := b.String()
	if len([]rune(result)) > 800 {
		result = string([]rune(result)[:800]) + "…"
	}
	return result
}

func sanitizeLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80]) + "…"
	}
	return s
}

// RenderAlreadyResolved produces a safe reply when a request is already handled.
func RenderAlreadyResolved() string {
	return "该请求已经处理完毕。"
}

// RenderInvalidOrExpired produces a safe reply for unknown/expired codes.
func RenderInvalidOrExpired() string {
	return "该请求无效、已失效或不属于当前会话。"
}

// RenderFormatHint produces a safe reply for malformed approval attempts.
func RenderFormatHint() string {
	return "请使用精确格式回复：\n允许 <请求码>\n拒绝 <请求码>"
}

// RenderDeliveryFailureHint produces a safe reply when delivery failed.
func RenderDeliveryFailureHint() string {
	return "权限通知发送失败。本地审批流程不受影响。"
}

// RenderGroupChatRejected produces a safe reply for group chat attempts.
func RenderGroupChatRejected() string {
	return "群聊不支持远程审批。请在私聊中使用。"
}
