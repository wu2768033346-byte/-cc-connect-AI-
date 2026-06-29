package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenhg5/cc-connect/config"
)

type dataDirScope struct {
	Line           int
	FirstTableLine int
	PrecedingTable string
	TrueTopLevel   bool
}

func main() {
	configPath := flag.String("config", "", "config.toml path")
	canaryRunDir := flag.String("canary-run-dir", "", "optional canary run directory for containment checks")
	flag.Parse()

	if strings.TrimSpace(*configPath) == "" {
		fmt.Fprintln(os.Stderr, "Error: --config is required")
		os.Exit(2)
	}
	if err := run(*configPath, *canaryRunDir); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(configPath, canaryRunDir string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	absConfig, err := filepath.Abs(configPath)
	if err != nil {
		absConfig = configPath
	}
	dataDir := expandUser(cfg.DataDir)
	absDataDir, err := filepath.Abs(dataDir)
	if err == nil {
		dataDir = absDataDir
	}
	scope, err := inspectDataDirScope(configPath)
	if err != nil {
		return err
	}

	fmt.Printf("CONFIG_PATH=%s\n", absConfig)
	fmt.Printf("DATA_DIR_TEXTUAL_LINE=%d\n", scope.Line)
	fmt.Printf("FIRST_TOML_TABLE_LINE=%d\n", scope.FirstTableLine)
	fmt.Printf("PRECEDING_TOML_TABLE=%s\n", emptyAsNone(scope.PrecedingTable))
	fmt.Printf("DATA_DIR_IS_TRUE_TOP_LEVEL=%t\n", scope.TrueTopLevel)
	fmt.Printf("CONFIG_LOADER_EFFECTIVE_DATA_DIR=%s\n", dataDir)
	fmt.Printf("DATA_DIR_IS_ABSOLUTE=%t\n", filepath.IsAbs(dataDir))
	fmt.Printf("DATA_DIR_INSIDE_CANARY_RUN=%t\n", insideDir(dataDir, canaryRunDir))
	for _, project := range cfg.Projects {
		workDir, _ := project.Agent.Options["work_dir"].(string)
		store := sessionStorePath(dataDir, project.Name, workDir)
		fmt.Printf("PROJECT=%s\n", project.Name)
		fmt.Printf("PROJECT_SESSION_STORE=%s\n", store)
		fmt.Printf("PROJECT_SESSION_STORE_IS_ABSOLUTE=%t\n", filepath.IsAbs(store))
		fmt.Printf("PROJECT_SESSION_STORE_INSIDE_CANARY_RUN=%t\n", insideDir(store, canaryRunDir))
	}
	return nil
}

func inspectDataDirScope(path string) (dataDirScope, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return dataDirScope{}, err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	scope := dataDirScope{FirstTableLine: 0}
	for i, line := range lines {
		trimmed := strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
		if isTomlTableHeader(trimmed) {
			scope.FirstTableLine = i + 1
			break
		}
	}

	currentTable := ""
	selected := dataDirScope{}
	for i, line := range lines {
		trimmed := strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
		if isDataDirKey(trimmed) {
			candidate := dataDirScope{
				Line:           i + 1,
				FirstTableLine: scope.FirstTableLine,
				PrecedingTable: currentTable,
				TrueTopLevel:   currentTable == "",
			}
			if selected.Line == 0 || dataDirValue(trimmed) != "" {
				selected = candidate
			}
		}
		if isTomlTableHeader(trimmed) {
			currentTable = strings.Trim(trimmed, "[]")
		}
	}
	if selected.Line != 0 {
		return selected, nil
	}
	return scope, nil
}

func isTomlTableHeader(line string) bool {
	return strings.HasPrefix(line, "[") && strings.Contains(line, "]")
}

func isDataDirKey(line string) bool {
	if line == "" || strings.HasPrefix(line, "#") {
		return false
	}
	if i := strings.Index(line, "#"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	return strings.HasPrefix(line, "data_dir") && strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(line, "data_dir")), "=")
}

func dataDirValue(line string) string {
	if i := strings.Index(line, "#"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	parts := strings.SplitN(line, "=", 2)
	if len(parts) != 2 {
		return ""
	}
	v := strings.TrimSpace(parts[1])
	v = strings.Trim(v, `"`)
	return strings.TrimSpace(v)
}

func emptyAsNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func expandUser(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func insideDir(path, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..")
}

func sessionStorePath(dataDir, name, workDir string) string {
	filename := name + ".json"
	if workDir != "" {
		abs, err := filepath.Abs(workDir)
		if err != nil {
			abs = workDir
		}
		h := sha256.Sum256([]byte(abs))
		filename = fmt.Sprintf("%s_%s.json", name, hex.EncodeToString(h[:4]))
	}
	for _, legacy := range []string{
		filepath.Join(dataDir, filename),
		filepath.Join(dataDir, strings.TrimSuffix(filename, ".json")+".sessions.json"),
	} {
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return filepath.Join(dataDir, "sessions", filename)
}
