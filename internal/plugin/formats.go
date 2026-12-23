package plugin

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Format names the output format of a models.command or a usage.command that bbflow
// reads in place of its JSON. The formats are the outputs of the built-in agent CLIs.
// An empty format is the JSON of a Catalog or a UsageReport.
type Format string

const (
	// FormatCodexModels is the output of `codex debug models`.
	FormatCodexModels Format = "codex-models"
	// FormatClaudeModels is the stream-json output of `claude -p` for an initialize
	// control request.
	FormatClaudeModels Format = "claude-models"
	// FormatAgyModels is the output of `agy models`.
	FormatAgyModels Format = "agy-models"
	// FormatPiModels is the output of `pi --list-models`.
	FormatPiModels Format = "pi-models"
	// FormatCodexUsage is a JSON-RPC session with `codex app-server`. bbflow writes the
	// requests to its standard input and keeps it open until the reply.
	FormatCodexUsage Format = "codex-usage"
	// FormatClaudeUsage is the output of `claude -p /usage`.
	FormatClaudeUsage Format = "claude-usage"
	// FormatClaudeUsageJSON is the stream-json report of `claude -p /usage`.
	FormatClaudeUsageJSON Format = "claude-usage-json"
	// FormatAgyUsage is the output of `agy -p /usage --output-format json`.
	FormatAgyUsage Format = "agy-usage"
)

// modelFormats read the output of a models.command in each model list format.
var modelFormats = map[Format]func(output []byte) (Catalog, error){
	FormatCodexModels:  parseCodexModels,
	FormatClaudeModels: parseClaudeModels,
	FormatAgyModels:    parseAgyModels,
	FormatPiModels:     parsePiModels,
}

// usageFormats read the output of a usage.command in each usage format. now resolves a
// reset time without a date.
var usageFormats = map[Format]func(output []byte, now time.Time) (UsageReport, error){
	FormatCodexUsage:      func(output []byte, _ time.Time) (UsageReport, error) { return parseCodexUsage(output) },
	FormatClaudeUsage:     parseClaudeUsage,
	FormatClaudeUsageJSON: parseClaudeReport,
	FormatAgyUsage:        func(output []byte, _ time.Time) (UsageReport, error) { return parseAgyUsage(output) },
}

// percent rounds a used part to one decimal and keeps it from 0 to 100.
func percent(used float64) float64 {
	return math.Round(min(max(used, 0), 100)*10) / 10
}

// lengthLabel names a limit by its length in minutes.
func lengthLabel(minutes int) string {
	switch {
	case minutes == 7*24*60:
		return "Weekly"
	case minutes > 0 && minutes%(24*60) == 0:
		return fmt.Sprintf("%d-day", minutes/(24*60))
	case minutes > 0 && minutes%60 == 0:
		return fmt.Sprintf("%d-hour", minutes/60)
	case minutes > 0:
		return fmt.Sprintf("%d-minute", minutes)
	}
	return "Limit"
}

// firstLine returns the first non-empty line of output, truncated to 200 bytes.
func firstLine(output []byte) string {
	for line := range strings.Lines(string(output)) {
		if line = strings.TrimSpace(line); line != "" {
			if len(line) > 200 {
				line = line[:200] + "…"
			}
			return line
		}
	}
	return ""
}
