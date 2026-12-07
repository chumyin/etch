package i18n

import (
	"testing"
	"time"
)

func BenchmarkResolveIndexExact(b *testing.B) {
	supported := []string{"en", "ja", "zh-Hans", "zh-Hant"}
	b.ReportAllocs()
	for b.Loop() {
		_ = ResolveIndex("zh-Hans", supported)
	}
}

func BenchmarkFormatInt(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = FormatInt("en", 123456)
	}
}

func BenchmarkFormatNumberFloat(b *testing.B) {
	opts := NumberOptions{MinFractionDigits: 1, MaxFractionDigits: 1}
	b.ReportAllocs()
	for b.Loop() {
		_ = FormatNumber("en", 12.5, opts)
	}
}

func BenchmarkFormatDateSkeleton(b *testing.B) {
	tm := time.Date(2026, time.January, 5, 15, 4, 0, 0, time.UTC)
	opts := DateOptions{Skeleton: "yMMMEdHm"}
	b.ReportAllocs()
	for b.Loop() {
		_ = FormatDate("zh-Hans", tm, opts)
	}
}

func BenchmarkFormatRelativeTimeAuto(b *testing.B) {
	opts := RelativeTimeOptions{Auto: true}
	b.ReportAllocs()
	for b.Loop() {
		_ = FormatRelativeTime("zh-Hans", -1, RelativeDay, opts)
	}
}

func BenchmarkFormatRelativeTimeNumeric(b *testing.B) {
	opts := RelativeTimeOptions{Auto: true}
	b.ReportAllocs()
	for b.Loop() {
		_ = FormatRelativeTime("en", -3, RelativeDay, opts)
	}
}
