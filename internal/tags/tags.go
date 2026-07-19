package tags

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const MaxCount = 32

var keyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,63}$`)

func Normalize(values []string) ([]string, error) {
	if len(values) > MaxCount {
		return nil, fmt.Errorf("at most %d tags are allowed", MaxCount)
	}

	unique := make(map[string]struct{}, len(values))
	for _, value := range values {
		key := strings.ToLower(strings.TrimSpace(value))
		if !keyPattern.MatchString(key) {
			return nil, fmt.Errorf("invalid tag %q", value)
		}
		unique[key] = struct{}{}
	}

	result := make([]string, 0, len(unique))
	for key := range unique {
		result = append(result, key)
	}
	sort.Strings(result)
	return result, nil
}

func MatchAll(available, required []string) bool {
	if len(required) == 0 {
		return true
	}

	set := make(map[string]struct{}, len(available))
	for _, tag := range available {
		set[tag] = struct{}{}
	}
	for _, tag := range required {
		if _, exists := set[tag]; !exists {
			return false
		}
	}
	return true
}
