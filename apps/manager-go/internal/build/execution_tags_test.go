package build

import (
	"reflect"
	"testing"
	"time"
)

func TestTimestampTag(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"utc", time.Date(2025, 9, 7, 19, 33, 12, 0, time.UTC), "20250907-193312"},
		{"local offset", time.Date(2025, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+8", 8*3600)), "20250102-030405"},
		{"midnight", time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC), "20241231-000000"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := TimestampTag(testCase.at); got != testCase.want {
				t.Fatalf("TimestampTag(%s) = %q, want %q", testCase.at, got, testCase.want)
			}
		})
	}
}

func TestImageTags(t *testing.T) {
	cases := []struct {
		name     string
		declared []string
		stamp    string
		want     []string
	}{
		{"stamp only", nil, "20250907-193312", []string{"20250907-193312"}},
		{"stamp plus declared", []string{"stable", "v1"}, "stamp", []string{"stamp", "stable", "v1"}},
		{"deduplicates declared", []string{"a", "b", "a"}, "stamp", []string{"stamp", "a", "b"}},
		{"declared stamp is not repeated", []string{"stamp", "b"}, "stamp", []string{"stamp", "b"}},
		{"no stamp", []string{"a"}, "", []string{"a"}},
		{"nothing at all", nil, "", []string{}},
		{"latest is only kept when declared", []string{"latest"}, "stamp", []string{"stamp", "latest"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := ImageTags(testCase.declared, testCase.stamp)
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("ImageTags(%v, %q) = %v, want %v", testCase.declared, testCase.stamp, got, testCase.want)
			}
		})
	}
}
