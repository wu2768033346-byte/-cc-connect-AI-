package weixinui

import (
	"fmt"
	"strings"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval/enforcecanary"
)

// RenderEnforceNotification produces a safe notification for a synthetic
// enforcement canary request.  Must explicitly state this is a synthetic
// Enforce Canary, not Shadow, and that real production enforcement is disabled.
func RenderEnforceNotification(
	project, session, toolName, summary, risk string,
	code remoteapproval.DisplayCode,
	arm *enforcecanary.ArmLease,
	ttlSec int,
) string {
	var b strings.Builder
	b.WriteString("远程权限执行验证\n\n")
	b.WriteString("状态：Enforce Canary（合成验证环境）\n")
	b.WriteString("效果：本次选择将调用权限Responder（fake Agent）\n")
	b.WriteString(fmt.Sprintf("项目：%s\n", sanitize(project)))
	b.WriteString(fmt.Sprintf("会话：%s\n", sanitize(session)))
	b.WriteString(fmt.Sprintf("工具：%s\n", sanitize(toolName)))
	b.WriteString(fmt.Sprintf("摘要：%s\n", sanitize(summary)))
	b.WriteString(fmt.Sprintf("风险：%s\n", sanitize(risk)))
	b.WriteString(fmt.Sprintf("请求码：%s\n", string(code)))
	b.WriteString(fmt.Sprintf("有效期：%d秒\n", ttlSec))
	if arm != nil {
		b.WriteString(fmt.Sprintf("Arm：已激活（预算剩余%d）\n", arm.RemainingRequests))
	}
	b.WriteString("\n执行允许 " + string(code) + "\n")
	b.WriteString("执行拒绝 " + string(code))

	result := b.String()
	if len([]rune(result)) > 800 {
		result = string([]rune(result)[:800]) + "..."
	}
	return result
}

// RenderEnforceResult produces a safe result reply.
func RenderEnforceResult(result enforcecanary.EnforceResult) string {
	switch result {
	case enforcecanary.ResultAllowed:
		return "Enforce Canary：权限Responder已调用（allow）。该结果仅用于合成验证，真实生产Enforce未启用。"
	case enforcecanary.ResultDenied:
		return "Enforce Canary：权限Responder已调用（deny）。该结果仅用于合成验证，真实生产Enforce未启用。"
	case enforcecanary.ResultAlreadyResolved:
		return "该请求已在本地处理完成。"
	case enforcecanary.ResultStaleRequest, enforcecanary.ResultArmExpired, enforcecanary.ResultArmConsumed, enforcecanary.ResultArmRevoked:
		return "该请求已过期、已处理或Arm已失效。"
	case enforcecanary.ResultKilled:
		return "Enforce Canary已被kill switch终止。"
	case enforcecanary.ResultPolicyDenied:
		return "该操作不被当前Arm策略允许。"
	case enforcecanary.ResultResponderFailed:
		return "权限Responder执行失败。该请求不能通过同一远程Token重试，请在本地检查。"
	case enforcecanary.ResultInternalError:
		return "内部一致性错误。Enforce Canary已自动终止。"
	default:
		return "未知结果。"
	}
}

func sanitize(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80]) + "..."
	}
	return s
}
