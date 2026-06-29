package remoteapproval

import (
	"path/filepath"
	"regexp"
	"strings"
)

// SanitizePermissionDisplay creates a SafePermissionDisplay from raw tool
// metadata.  It NEVER exposes raw ToolInput, tokens, secrets, paths with
// usernames, or command bodies.
func SanitizePermissionDisplay(toolName string, toolInput map[string]any, projectName, sessionName string, code DisplayCode, expiresAt interface{}) SafePermissionDisplay {
	d := SafePermissionDisplay{
		ToolName:           toolName,
		ProjectDisplayName: projectName,
		SessionDisplayName: sessionName,
		DisplayCode:        code,
		SafeToDisplay:      true,
		RiskLevel:          classifyRisk(toolName, toolInput),
	}
	d.Summary = buildSummary(toolName, toolInput, &d.SafeToDisplay)
	return d
}

func classifyRisk(toolName string, input map[string]any) RiskLevel {
	switch strings.ToLower(toolName) {
	case "bash":
		cmd := extractString(input, "command")
		if cmd == "" {
			return RiskMedium
		}
		lower := strings.ToLower(cmd)
		highRisk := []string{"rm ", "sudo", "chmod", "chown", "kill", "shutdown", "reboot",
			"mkfs", "dd ", "fdisk", "format", "del ", "rd "}
		for _, kw := range highRisk {
			if strings.Contains(lower, kw) {
				return RiskHigh
			}
		}
		if strings.Contains(lower, "curl") || strings.Contains(lower, "wget") {
			return RiskMedium
		}
		return RiskLow
	case "write", "edit", "Write", "Edit":
		return RiskMedium
	case "read", "Read":
		return RiskLow
	case "web_search", "WebSearch", "web_fetch", "WebFetch":
		return RiskLow
	default:
		return RiskUnknown
	}
}

func buildSummary(toolName string, input map[string]any, safe *bool) string {
	switch strings.ToLower(toolName) {
	case "bash":
		return summarizeBash(input, safe)
	case "read":
		return summarizeRead(input, safe)
	case "write", "edit":
		return summarizeWrite(input, safe)
	case "web_search", "websearch":
		return "网络搜索"
	case "web_fetch", "webfetch":
		return summarizeWebFetch(input, safe)
	default:
		return summarizeUnknown(safe)
	}
}

func summarizeBash(input map[string]any, safe *bool) string {
	cmd := extractString(input, "command")
	if cmd == "" {
		return sanitizeText("Bash (未知命令)", safe)
	}
	lower := strings.ToLower(strings.TrimSpace(cmd))
	switch {
	case strings.HasPrefix(lower, "ls") || strings.HasPrefix(lower, "dir"):
		return "列出目录内容"
	case strings.HasPrefix(lower, "cat") || strings.HasPrefix(lower, "type"):
		return "读取文件"
	case strings.HasPrefix(lower, "echo") || strings.HasPrefix(lower, "printf"):
		return "输出文本"
	case strings.HasPrefix(lower, "git"):
		return "Git 操作"
	case strings.HasPrefix(lower, "go "), strings.HasPrefix(lower, "python"), strings.HasPrefix(lower, "node"):
		return sanitizedCmdBasename(cmd)
	case strings.Contains(lower, "rm ") || strings.Contains(lower, "del "):
		return "删除文件/目录"
	default:
		return sanitizedCmdBasename(cmd)
	}
}

func sanitizedCmdBasename(cmd string) string {
	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return "Bash 操作"
	}
	base := filepath.Base(parts[0])
	if isSafeExecutable(base) {
		return base + " 操作"
	}
	return "Bash 操作"
}

func isSafeExecutable(name string) bool {
	lower := strings.ToLower(name)
	safe := []string{"go", "python", "python3", "node", "npm", "cargo", "make", "cmake",
		"git", "curl", "wget", "cat", "echo", "ls", "dir", "grep", "find",
		"head", "tail", "wc", "sort", "uniq", "diff", "env", "printenv", "which"}
	for _, s := range safe {
		if lower == s {
			return true
		}
	}
	return false
}

func summarizeRead(input map[string]any, safe *bool) string {
	path := extractString(input, "file_path")
	if path == "" {
		return sanitizeText("读取文件", safe)
	}
	return sanitizeText("读取 "+sanitizePath(path), safe)
}

func summarizeWrite(input map[string]any, safe *bool) string {
	path := extractString(input, "file_path")
	if path == "" {
		return sanitizeText("*编辑/写入文件（高风险）", safe)
	}
	return sanitizeText("*编辑/写入 "+sanitizePath(path)+"（高风险）", safe)
}

func summarizeWebFetch(input map[string]any, safe *bool) string {
	url := extractString(input, "url")
	if url == "" {
		return "网络请求"
	}
	host := extractHost(url)
	if host != "" {
		return "访问 " + sanitizeText(host, safe)
	}
	return "网络请求"
}

func summarizeUnknown(safe *bool) string {
	return sanitizeText("该工具参数无法安全展示，请在本地终端审查。", safe)
}

// ── helpers ──────────────────────────────────────────────────────

func extractString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func sanitizeText(text string, safe *bool) string {
	redacted := redactSecrets(text)
	if redacted != text {
		*safe = false
	}
	return truncateText(redacted, 120)
}

func truncateText(text string, maxLen int) string {
	runes := []rune(text)
	if len(runes) <= maxLen {
		return text
	}
	return string(runes[:maxLen]) + "…"
}

func sanitizePath(path string) string {
	p := filepath.Base(path)
	if p == "." || p == "/" || p == "\\" {
		return path
	}
	return p
}

// secretPatterns matches known secret/credential patterns that must be redacted.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9\-._~+/]+=*`),
	regexp.MustCompile(`(?i)api[_-]?key[=:]\s*\S+`),
	regexp.MustCompile(`(?i)access[_-]?token[=:]\s*\S+`),
	regexp.MustCompile(`(?i)refresh[_-]?token[=:]\s*\S+`),
	regexp.MustCompile(`(?i)auth[_-]?token[=:]\s*\S+`),
	regexp.MustCompile(`(?i)password[=:]\s*\S+`),
	regexp.MustCompile(`(?i)secret[=:]\s*\S+`),
	regexp.MustCompile(`(?i)cookie[=:]\s*\S+`),
	regexp.MustCompile(`sk-[A-Za-z0-9]{32,}`),
	regexp.MustCompile(`ghp_[A-Za-z0-9]{36}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]+-----`),
	regexp.MustCompile(`(?i)eyJ[A-Za-z0-9\-_]+\.eyJ[A-Za-z0-9\-_]+`), // JWT
}

func redactSecrets(text string) string {
	result := text
	for _, p := range secretPatterns {
		result = p.ReplaceAllString(result, "[已脱敏]")
	}
	return result
}

var hostRegex = regexp.MustCompile(`https?://([^/?#]+)`)

func extractHost(rawURL string) string {
	matches := hostRegex.FindStringSubmatch(rawURL)
	if len(matches) >= 2 {
		return matches[1]
	}
	return ""
}
