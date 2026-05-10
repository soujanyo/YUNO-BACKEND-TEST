package ingestion

import (
	"strings"
	"time"
)

// normalizeType standardizes transaction type values.
func normalizeType(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch lower {
	case "payment", "charge", "sale", "purchase":
		return "payment"
	case "refund", "reversal", "credit", "return":
		return "refund"
	default:
		return lower
	}
}

// normalizeStatus standardizes transaction status values.
func normalizeStatus(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch lower {
	case "settled", "completed", "success", "processed":
		return "settled"
	case "pending", "processing", "in_progress":
		return "pending"
	case "failed", "rejected", "declined":
		return "failed"
	default:
		return lower
	}
}

// parseTimestamp attempts to parse a timestamp string using the provided layout.
// Falls back to common formats if the primary layout fails.
func parseTimestamp(raw string, layout string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(layout, raw); err == nil {
		return t.UTC(), nil
	}

	// Fallback formats
	fallbacks := []string{
		time.RFC3339,
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"02/01/2006 15:04:05",
		"01/02/2006 15:04:05",
		"2006-01-02",
	}
	for _, f := range fallbacks {
		if t, err := time.Parse(f, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, &time.ParseError{Layout: layout, Value: raw}
}
