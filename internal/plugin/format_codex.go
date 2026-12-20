package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// parseCodexModels reads the JSON catalog of `codex debug models`. The efforts of the
// list are the default choices of the manifest.
func parseCodexModels(output []byte) (Catalog, error) {
	catalog := Catalog{Models: []Model{}}
	var data struct {
		Models []struct {
			Slug       string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
			Default    string `json:"default_reasoning_level"`
			Levels     []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(output, &data); err != nil {
		return catalog, err
	}
	for _, m := range data.Models {
		if m.Visibility != "list" || !ValidModelName(m.Slug) {
			continue
		}
		model := Model{ID: m.Slug, Name: m.Slug, Efforts: []string{}}
		for _, level := range m.Levels {
			if ValidEffortName(level.Effort) {
				model.Efforts = append(model.Efforts, level.Effort)
			}
		}
		if slices.Contains(model.Efforts, m.Default) {
			model.Default = m.Default
		}
		catalog.Models = append(catalog.Models, model)
	}
	if len(catalog.Models) == 0 {
		return catalog, errors.New("the list has no models")
	}
	return catalog, nil
}

const codexUsageRequests = `{"method":"initialize","id":0,"params":{"clientInfo":{"name":"bbflow","version":"1"}}}
{"method":"initialized"}
{"method":"account/rateLimits/read","id":1}
`

// codexDone accepts the reply of the rate limit request of codexUsageRequests.
func codexDone(line []byte) bool {
	var reply struct {
		ID json.RawMessage `json:"id"`
	}
	return json.Unmarshal(line, &reply) == nil && string(reply.ID) == "1"
}

type codexWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins int     `json:"windowDurationMins"`
	ResetsAt           int64   `json:"resetsAt"`
}

type codexReply struct {
	Result *struct {
		RateLimits *struct {
			Primary   *codexWindow `json:"primary"`
			Secondary *codexWindow `json:"secondary"`
			PlanType  string       `json:"planType"`
		} `json:"rateLimits"`
		ResetCredits struct {
			AvailableCount *int32 `json:"availableCount"`
			Credits        []struct {
				Status    string `json:"status"`
				ExpiresAt int64  `json:"expiresAt"`
			} `json:"credits"`
		} `json:"rateLimitResetCredits"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// parseCodexUsage reads the JSON-RPC reply line of account/rateLimits/read.
func parseCodexUsage(output []byte) (UsageReport, error) {
	for line := range bytes.Lines(output) {
		if !codexDone(bytes.TrimSpace(line)) {
			continue
		}
		var reply codexReply
		if err := json.Unmarshal(line, &reply); err != nil {
			return UsageReport{}, fmt.Errorf("cannot read the rate limits of Codex: %w", err)
		}
		if reply.Error != nil {
			return UsageReport{}, fmt.Errorf("Codex did not read its rate limits: %s", reply.Error.Message)
		}
		if reply.Result == nil || reply.Result.RateLimits == nil {
			return UsageReport{}, errors.New("Codex reports no rate limits for this account")
		}
		limits := reply.Result.RateLimits
		var windows []UsageWindow
		for _, w := range []*codexWindow{limits.Primary, limits.Secondary} {
			if w == nil {
				continue
			}
			window := UsageWindow{Label: lengthLabel(w.WindowDurationMins), Used: percent(w.UsedPercent)}
			if w.ResetsAt > 0 {
				window.Resets = time.Unix(w.ResetsAt, 0).UTC().Format(time.RFC3339)
			}
			windows = append(windows, window)
		}
		if len(windows) == 0 {
			return UsageReport{}, errors.New("Codex reports no rate limits for this account")
		}
		plan := limits.PlanType
		if plan == "unknown" {
			plan = ""
		}
		report := UsageReport{Plan: plan, Groups: []UsageGroup{{Windows: windows}}}
		if summary := reply.Result.ResetCredits; summary.AvailableCount != nil && *summary.AvailableCount >= 0 {
			resets := &ResetCredits{AvailableCount: *summary.AvailableCount}
			for _, credit := range summary.Credits {
				if credit.Status == "available" && credit.ExpiresAt > 0 {
					expiry := time.Unix(credit.ExpiresAt, 0).UTC().Format(time.RFC3339)
					resets.Expirations = append(resets.Expirations, expiry)
				}
			}
			slices.Sort(resets.Expirations)
			report.ResetCredits = resets
		}
		return report, nil
	}
	return UsageReport{}, errors.New("Codex did not answer the rate limit request")
}
