package job

import (
	"math"
	"testing"
)

func TestParseEmployment(t *testing.T) {
	cases := map[string]Employment{
		"":                   EmploymentUnknown,
		"FullTime":           FullTime,
		"Full-time Remote":   FullTime,
		"fulltime_permanent": FullTime,
		"full_time":          FullTime,
		"permanent":          FullTime,
		"PartTime":           PartTime,
		"Part Time":          PartTime,
		"parttime_permanent": PartTime,
		"Contract":           Contract,
		"Contractor":         Contract,
		"Temporary":          Contract,
		"freelance":          Freelance,
		"Intern":             Internship,
		"internship":         Internship,
		"smart-contracts":    EmploymentUnknown,
	}
	for in, want := range cases {
		if got := ParseEmployment(in); got != want {
			t.Errorf("ParseEmployment(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHourlyUSD(t *testing.T) {
	cases := []struct {
		amount           float64
		currency, period string
		want             float64
		ok               bool
	}{
		{104000, "USD", "1 YEAR", 50, true},
		{40, "usd", "hourly", 40, true},
		{2000, "USD", "per-month-salary", 2000 * 12 / 2080.0, true},
		{100, "EUR", "hour", 115, true},
		{100, "JPY", "hour", 0, false},
		{100, "USD", "", 0, false},
	}
	for _, c := range cases {
		got, ok := HourlyUSD(c.amount, c.currency, c.period)
		if ok != c.ok || math.Abs(got-c.want) > 0.01 {
			t.Errorf("HourlyUSD(%v, %q, %q) = %v, %v; want %v, %v", c.amount, c.currency, c.period, got, ok, c.want, c.ok)
		}
	}
}

func TestText(t *testing.T) {
	escaped := `&lt;p&gt;We build &amp;amp; ship.&lt;/p&gt;&lt;ul&gt;&lt;li&gt;Go&lt;/li&gt;&lt;li&gt;React&lt;/li&gt;&lt;/ul&gt;`
	if got, want := Text(escaped), "We build & ship.\nGo\nReact"; got != want {
		t.Errorf("Text(escaped) = %q, want %q", got, want)
	}
	if got, want := Text(`<b>Hi</b>&nbsp;there<br>next`), "Hi there\nnext"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
}

func TestFingerprint(t *testing.T) {
	a := Fingerprint("ElevenLabs", "Full-Stack Engineer (Backend Leaning)")
	b := Fingerprint("Elevenlabs", "Full Stack Engineer - Backend Leaning")
	if a != b {
		t.Errorf("fingerprints differ: %q vs %q", a, b)
	}
	reposts := []string{
		"Sr. Full-Stack Software Engineer | Remote - Contract",
		"Sr. Full-Stack Software Engineer, Remote- Contract",
		"Sr. Full-Stack Software Engineer | Global, Remote - Contract",
		"Senior Full Stack Software Engineer (Remote)",
	}
	want := Fingerprint("Xperteez", reposts[0])
	if want != "xperteez|senior full stack software engineer" {
		t.Errorf("fingerprint = %q", want)
	}
	for _, title := range reposts[1:] {
		if got := Fingerprint("Xperteez", title); got != want {
			t.Errorf("Fingerprint(%q) = %q, want %q", title, got, want)
		}
	}
	if Fingerprint("Co", "Software Engineer - Backend") == Fingerprint("Co", "Software Engineer") {
		t.Error("different roles share a fingerprint")
	}
}
