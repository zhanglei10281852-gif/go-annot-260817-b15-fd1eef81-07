// Package alert defines boundary alert types and helpers used to surface
// anomalies such as gold price mutations, negative inventory and missing台账.
package alert

import "fmt"

// Severity ranks an alert's importance.
type Severity string

const (
	// Info is informational, no action required.
	Info Severity = "info"
	// Warning indicates a deviation that needs review.
	Warning Severity = "warning"
	// Critical indicates an error that blocks a clean reconciliation.
	Critical Severity = "critical"
)

// Alert is a single boundary alert raised during reconciliation.
type Alert struct {
	Code     string         `json:"code"`
	Severity Severity       `json:"severity"`
	StoreID  string         `json:"store_id,omitempty"`
	Message  string         `json:"message"`
	Detail   map[string]any `json:"detail,omitempty"`
}

// New is a convenience constructor.
func New(code string, sev Severity, storeID, msg string, detail map[string]any) Alert {
	return Alert{Code: code, Severity: sev, StoreID: storeID, Message: msg, Detail: detail}
}

// String renders an alert for human-readable logging.
func (a Alert) String() string {
	if a.StoreID == "" {
		return fmt.Sprintf("[%s][%s] %s", a.Severity, a.Code, a.Message)
	}
	return fmt.Sprintf("[%s][%s][%s] %s", a.Severity, a.Code, a.StoreID, a.Message)
}

// Set is a collection of alerts with convenience counters.
type Set struct {
	items []Alert
}

// Add appends one or more alerts.
func (s *Set) Add(a ...Alert) { s.items = append(s.items, a...) }

// Items returns the alerts in insertion order.
func (s *Set) Items() []Alert { return append([]Alert(nil), s.items...) }

// CountBySeverity counts alerts of a given severity.
func (s *Set) CountBySeverity(sev Severity) int {
	n := 0
	for _, a := range s.items {
		if a.Severity == sev {
			n++
		}
	}
	return n
}

// Len returns the total number of alerts.
func (s *Set) Len() int { return len(s.items) }

// HasCritical reports whether any critical alert is present.
func (s *Set) HasCritical() bool { return s.CountBySeverity(Critical) > 0 }
