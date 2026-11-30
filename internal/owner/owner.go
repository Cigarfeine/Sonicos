package owner

import (
	"strings"
	"sync"
)

var (
	mu   sync.RWMutex
	list []string
)

func Set(jids []string) {
	mu.Lock()
	defer mu.Unlock()
	list = append([]string(nil), jids...)
}

func List() []string {
	mu.RLock()
	defer mu.RUnlock()
	return append([]string(nil), list...)
}

func IsOwner(sender string) bool {
	mu.RLock()
	owners := list
	mu.RUnlock()
	target := Normalize(sender)
	if target == "" {
		return false
	}
	for _, owner := range owners {
		if Normalize(owner) == target {
			return true
		}
	}
	return false
}

func Configured() bool {
	return len(List()) > 0
}

func Normalize(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, "@"); idx >= 0 {
		raw = raw[:idx]
	}
	if idx := strings.Index(raw, ":"); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.ToLower(raw)
}

func ParseList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, part := range parts {
		normalized := Normalize(part)
		if normalized == "" {
			continue
		}
		if _, dup := seen[normalized]; dup {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	return out
}
