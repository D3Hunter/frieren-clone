package issuestats

import "strings"

// Severity returns the first configured severity label present on the issue.
// The returned spelling is the configured one. If none of those match, the
// first severity/ label on the issue is used. An issue with no severity label
// returns an empty string.
func Severity(labels, severityLabels []string) string {
	for _, want := range severityLabels {
		if hasLabel(labels, want) {
			return want
		}
	}
	for _, label := range labels {
		if strings.HasPrefix(strings.ToLower(label), "severity/") {
			return label
		}
	}
	return ""
}

// Components returns the component labels on the issue. Configured labels come
// first, in configured order and spelling. Other component/ labels on the same
// issue follow, in the issue's label order. An issue with no component label
// is listed under its sig/ labels instead. The result is empty when the issue
// has neither.
func Components(labels, componentLabels []string) []string {
	var matched []string
	seen := map[string]struct{}{}
	add := func(label string) {
		key := strings.ToLower(label)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		matched = append(matched, label)
	}
	for _, want := range componentLabels {
		if hasLabel(labels, want) {
			add(want)
		}
	}
	var sigs []string
	for _, label := range labels {
		switch {
		case strings.HasPrefix(strings.ToLower(label), "component/"):
			add(label)
		case strings.HasPrefix(strings.ToLower(label), "sig/"):
			sigs = append(sigs, label)
		}
	}
	if len(matched) == 0 {
		for _, label := range sigs {
			add(label)
		}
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
