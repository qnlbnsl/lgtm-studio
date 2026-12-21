package titles

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFromText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ text, want string }{
		{"", ""},
		{" \t\n ", ""},
		{"  Please, I would like to add a weekly report for each project. Keep the reports short.", "Add a weekly report for each project"},
		{"Can we keep Node.js release notes together? This is for the release team.", "Keep Node.js release notes together"},
		{"Audit   active projects\n for stale branches", "Audit active projects for stale branches"},
		{"Add a dark theme\r\n \r\nKeep the light theme.", "Add a dark theme"},
		{"Please.", "Please"},
		{"As a developer, I want to be able to run tests only for changed files so that reviews finish faster.", "Run tests only for changed files"},
		{"The goal is to simplify onboarding for new contributors.", "Simplify onboarding for new contributors"},
		{"Why does the server crash when I open the settings page?", "Why does the server crash"},
		{"Hi! Could you please help me fix the login redirect loop so that people can sign in again?", "Fix the login redirect loop"},
		{"Please run tests only for changed files, then publish the results to the dashboard.", "Run tests only for changed files"},
		{"I’d like you to make tests run only for changed files so that reviews finish faster", "Make tests run only for changed files"},
		{"We need to restore the nightly backups before updating all production machines.", "Restore the nightly backups"},
		{"Investigate slow dashboard rendering and add a benchmark for every view", "Investigate slow dashboard rendering"},
		{"Document the new deployment procedure for the support team", "Document the new deployment procedure"},
		{"Fix the .env parser for v2.1.0. Test it.", "Fix the .env parser for v2.1.0"},
		{"¿Cómo funciona la caché? Muestra un ejemplo.", "¿Cómo funciona la caché"},
		{"修复登录重定向，保留现有的测试。第二句。", "修复登录重定向"},
		{"مراجعة أداء البحث؟ ثم أضف اختبارات.", "مراجعة أداء البحث"},
		{"通知を有効にする。設定も変更する。", "通知を有効にする"},
		{"🔍 Debug café sync", "🔍 Debug café sync"},
		{strings.Repeat("界", 60), strings.Repeat("界", 24)},
		{"ab " + strings.Repeat("界", 60), "ab " + strings.Repeat("界", 24)},
		{strings.Repeat("é", 16384), strings.Repeat("é", 24)},
	} {
		if got := FromText(tt.text); got != tt.want {
			t.Errorf("FromText(%.100q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func FuzzFromText(f *testing.F) {
	for _, text := range []string{"...", "Please, please,", "  \t", "👋 你好世界！", strings.Repeat("🚀🚀🚀🚀 ", 10)} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if !utf8.ValidString(text) {
			t.Skip()
		}
		got := FromText(text)
		if !utf8.ValidString(got) || len(got) > 128 || utf8.RuneCountInString(got) > 42 ||
			len(strings.Fields(got)) > 7 || strings.TrimSpace(got) != got ||
			(got == "") != (strings.TrimSpace(text) == "") {
			t.Errorf("Invalid generated title %q for %.100q", got, text)
		}
	})
}
