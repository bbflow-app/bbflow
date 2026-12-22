package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ExpandTilde replaces a leading "~/" with the home directory of the user. Then a command
// that runs BBFLOW_PROGRAM does not need to expand the tilde.
func ExpandTilde(path string) string {
	if !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	return filepath.Join(home, path[2:])
}

// baseEnv returns the environment of a command of the manifest.
func (p *Plugin) baseEnv(program string) []string {
	return []string{
		"BBFLOW_PLUGIN_API=" + strconv.Itoa(CurrentAPIVersion),
		"BBFLOW_PLUGIN_ID=" + string(p.manifest.ID),
		"BBFLOW_PROGRAM=" + ExpandTilde(ResolveProgram(p.manifest, program)),
	}
}

// ListModels runs models.command through run.Exec. It reads the output in models.format,
// or as the JSON of a Catalog, and it validates the list.
func (p *Plugin) ListModels(ctx context.Context, run Runner, program string) (Catalog, error) {
	spec := p.manifest.Models
	var output string
	var err error
	if m := p.manifest; m.binary != "" {
		output, err = run.ExecProgram(ctx, m.binary, []string{"model-list", string(m.ID)}, p.baseEnv(program), ModelListTimeout, ModelListLimit)
	} else {
		output, err = run.Exec(ctx, spec.Command, p.baseEnv(program), ModelListTimeout, ModelListLimit)
	}
	if err != nil {
		return Catalog{}, fmt.Errorf("%s did not list its models: %w", p.manifest.Name, err)
	}
	var raw Catalog
	if parse := modelFormats[spec.Format]; parse != nil {
		raw, err = parse([]byte(output))
	} else {
		err = json.Unmarshal([]byte(output), &raw)
	}
	if err != nil {
		return Catalog{}, fmt.Errorf("cannot read the model list of %s: %w", p.manifest.Name, err)
	}
	raw.Type = p.manifest.ID
	if raw.Source == "" {
		raw.Source = spec.Command
	}
	if len(raw.Efforts) == 0 {
		raw.Efforts = spec.Efforts
	}
	return ValidateCatalog(raw)
}

// CheckUsage runs usage.command. It reads the output in usage.format, or as the JSON of a
// UsageReport, and it validates the report. For FormatCodexUsage, the command gets the
// JSON-RPC requests through run.ExecUntil.
func (p *Plugin) CheckUsage(ctx context.Context, run Runner, program string) (UsageReport, error) {
	spec := p.manifest.Usage
	now := time.Now()
	env := append(p.baseEnv(program), "BBFLOW_NOW="+now.UTC().Format(time.RFC3339))
	var output string
	var err error
	if m := p.manifest; m.binary != "" {
		output, err = run.ExecProgram(ctx, m.binary, []string{"usage", string(m.ID)}, env, UsageTimeout, UsageLimit)
	} else if spec.Format == FormatCodexUsage {
		output, err = run.ExecUntil(ctx, spec.Command, codexUsageRequests, codexDone, env, UsageTimeout, UsageLimit)
	} else {
		output, err = run.Exec(ctx, spec.Command, env, UsageTimeout, UsageLimit)
	}
	if err != nil {
		return UsageReport{}, fmt.Errorf("%s did not read its usage: %w", p.manifest.Name, err)
	}
	var raw UsageReport
	parse := usageFormats[spec.Format]
	// External manifests using claude-usage still run the text command.
	if spec.Format == FormatClaudeUsage && p.Origin() == OriginBuiltin {
		parse = parseClaudeReport
	}
	if parse != nil {
		if raw, err = parse([]byte(output), now); err != nil {
			return UsageReport{}, err
		}
	} else {
		// The JSON format accepts only the plan and groups.
		var data struct {
			Plan   string       `json:"plan"`
			Groups []UsageGroup `json:"groups"`
		}
		if err := json.Unmarshal([]byte(output), &data); err != nil {
			return UsageReport{}, fmt.Errorf("cannot read the usage of %s: %w", p.manifest.Name, err)
		}
		raw.Plan, raw.Groups = data.Plan, data.Groups
	}
	return ValidateUsageReport(raw)
}
