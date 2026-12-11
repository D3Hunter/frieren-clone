package issuestats

import "strings"

// Severity returns the first configured severity label present on the issue.
// The returned spelling is the configured one. Issues with none of the labels
// are "other".
func Severity(labels, severityLabels []string) string {
	for _, want := range severityLabels {
		if hasLabel(labels, want) {
			return want
		}
	}
	return "other"
}

// Components returns every configured component label present on the issue, in
// configured order. The returned spelling is the configured one. Issues with
// none of the labels are a single "other" component.
func Components(labels, componentLabels []string) []string {
	var matched []string
	for _, want := range componentLabels {
		if hasLabel(labels, want) {
			matched = append(matched, want)
		}
	}
	if len(matched) == 0 {
		return []string{"other"}
	}
	return matched
}

func hasLabel(labels []string, want string) bool {
	for _, label := range labels {
		if strings.EqualFold(label, want) {
			return true
		}
	}
	return false
}
