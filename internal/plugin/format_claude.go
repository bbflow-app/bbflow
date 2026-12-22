package plugin

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	claudeLine  = regexp.MustCompile(`^Current (session|week)(?: \(([^)]*)\))?: ([0-9]+(?:\.[0-9]+)?)% used(?: · [^·]+ of [0-9]+[a-z]*)?(?: · resets (.+))?$`)
	claudeReset = regexp.MustCompile(`^(?:([A-Z][a-z]{2}) ([0-9]{1,2}) at )?([0-9]{1,2})(?::([0-9]{2}))?(am|pm)(?: \(([^)]+)\))?$`)
)

// claudeReply is the reply line of Claude Code to an initialize control request.
type claudeReply struct {
	Type     string `json:"type"`
	Response struct {
		Error    string `json:"error"`
		Response struct {
			Models []struct {
				Value    string   `json:"value"`
				Resolved string   `json:"resolvedModel"`
				Name     string   `json:"displayName"`
				Overflow bool     `json:"overflow"`
				Efforts  []string `json:"supportedEffortLevels"`
			} `json:"models"`
		} `json:"response"`
	} `json:"response"`
}

// parseClaudeModels reads the models of a claudeReply. The aliases come first, each with
// the name of its current model. The full names of the models follow. The list leaves out
// the default, which is the CLI default of the menu, and the older models that Claude
// Code marks as overflow.
func parseClaudeModels(output []byte) (Catalog, error) {
	for line := range bytes.Lines(output) {
		var reply claudeReply
		if json.Unmarshal(line, &reply) != nil || reply.Type != "control_response" {
			continue
		}
		if reply.Response.Error != "" {
			return Catalog{}, errors.New(reply.Response.Error)
		}
		var aliases, full []Model
		for _, m := range reply.Response.Response.Models {
			if m.Value == "default" || m.Overflow {
				continue
			}
			efforts := slices.DeleteFunc(append([]string{}, m.Efforts...), func(e string) bool { return !ValidEffortName(e) })
			id := cmp.Or(m.Resolved, m.Value)
			if m.Value != id && ValidModelName(m.Value) {
				aliases = append(aliases, Model{ID: m.Value, Name: fmt.Sprintf("%s (%s)", m.Value, cmp.Or(m.Name, id)), Efforts: efforts})
			}
			if ValidModelName(id) && !slices.ContainsFunc(full, func(f Model) bool { return f.ID == id }) {
				full = append(full, Model{ID: id, Name: id, Efforts: efforts})
			}
		}
		if len(aliases)+len(full) == 0 {
			return Catalog{}, errors.New("the list has no models")
		}
		return Catalog{Models: append(aliases, full...)}, nil
	}
	return Catalog{}, errors.New("Claude Code did not answer the model request")
}

// parseClaudeUsage reads the limit lines of `claude -p /usage`. now resolves a reset time
// without a date.
func parseClaudeUsage(output []byte, now time.Time) (UsageReport, error) {
	var windows []UsageWindow
	for line := range strings.Lines(string(output)) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Current ") {
			continue
		}
		match := claudeLine.FindStringSubmatch(line)
		if match == nil {
			return UsageReport{}, fmt.Errorf("cannot read the usage line %q of Claude Code", line)
		}
		window := UsageWindow{Label: "5-hour"}
		if match[1] == "week" {
			window.Label = "Weekly"
		}
		if match[2] != "" && match[2] != "all models" {
			window.Model = match[2]
		}
		used, err := strconv.ParseFloat(match[3], 64)
		if err != nil {
			return UsageReport{}, fmt.Errorf("cannot read the usage line %q of Claude Code", line)
		}
		window.Used = percent(used)
		if match[4] != "" {
			resets, err := claudeResetTime(match[4], now)
			if err != nil {
				return UsageReport{}, fmt.Errorf("cannot read the reset time %q of Claude Code: %w", match[4], err)
			}
			window.Resets = resets.UTC().Format(time.RFC3339)
		}
		windows = append(windows, window)
	}
	if len(windows) == 0 {
		if line := firstLine(output); line != "" {
			return UsageReport{}, fmt.Errorf("Claude Code printed no usage limits: %s", line)
		}
		return UsageReport{}, errors.New("Claude Code printed no usage limits")
	}
	return UsageReport{Groups: []UsageGroup{{Windows: windows}}}, nil
}

func claudeResetTime(text string, now time.Time) (time.Time, error) {
	match := claudeReset.FindStringSubmatch(text)
	if match == nil {
		return time.Time{}, errors.New("unknown format")
	}
	location := time.Local
	if match[6] != "" {
		var err error
		if location, err = time.LoadLocation(match[6]); err != nil {
			return time.Time{}, err
		}
	}
	hour, _ := strconv.Atoi(match[3])
	minute, _ := strconv.Atoi(cmp.Or(match[4], "0"))
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}, errors.New("invalid time")
	}
	hour %= 12
	if match[5] == "pm" {
		hour += 12
	}
	now = now.In(location)
	if match[1] == "" {
		reset := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, location)
		if reset.Before(now.Add(-time.Hour)) {
			reset = reset.AddDate(0, 0, 1)
		}
		return reset, nil
	}
	day, err := time.Parse("Jan 2", match[1]+" "+match[2])
	if err != nil {
		return time.Time{}, err
	}
	cutoff := now.AddDate(0, 0, -1)
	reset := time.Date(cutoff.Year(), day.Month(), day.Day(), hour, minute, 0, 0, location)
	if reset.Before(cutoff) {
		reset = time.Date(cutoff.Year()+1, day.Month(), day.Day(), hour, minute, 0, 0, location)
	}
	return reset, nil
}

// parseClaudeReport reads only the structured plan meters. The same stream
// can include cached percentages in the human-readable result even when
// the CLI got no meters. It can also contain private session metadata.
func parseClaudeReport(output []byte, now time.Time) (UsageReport, error) {
	type scope struct {
		Name string `json:"display_name"`
	}
	type meter struct {
		Kind    string
		Percent *float64
		Reset   *time.Time `json:"resets_at"`
		Scope   struct{ Model, Surface scope }
	}
	for line := range bytes.Lines(output) {
		var event struct {
			Type   string
			Report struct {
				Rates struct{ Limits []meter } `json:"rate_limits"`
			} `json:"usage_report"`
		}
		if json.Unmarshal(line, &event) != nil || event.Type != "assistant" {
			continue
		}
		var windows []UsageWindow
		for _, row := range event.Report.Rates.Limits {
			if row.Percent == nil || *row.Percent < 0 || *row.Percent > 100 {
				continue
			}
			w := UsageWindow{Used: *row.Percent}
			switch row.Kind {
			case "session":
				w.Label = "5-hour"
			case "weekly_all", "weekly_scoped":
				w.Label = "Weekly"
			default:
				continue
			}
			w.Model = strings.TrimSpace(strings.Join([]string{row.Scope.Model.Name, row.Scope.Surface.Name}, " "))
			if row.Kind == "weekly_scoped" && w.Model == "" {
				continue
			}
			if row.Reset != nil {
				if !row.Reset.After(now) {
					continue
				}
				w.Resets = row.Reset.UTC().Format(time.RFC3339)
			}
			windows = append(windows, w)
		}
		if len(windows) > 0 {
			return UsageReport{Groups: []UsageGroup{{Windows: windows}}}, nil
		}
	}
	return UsageReport{}, errors.New("Claude Code returned no current plan limits")
}
