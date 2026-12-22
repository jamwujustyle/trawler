package match

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
	"github.com/jamwujustyle/trawler/internal/profile"
)

var now = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func exampleProfile(t *testing.T) *profile.Profile {
	t.Helper()
	data, err := os.ReadFile("../../profile.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := profile.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLocate(t *testing.T) {
	p := exampleProfile(t)
	cases := []struct {
		loc, title string
		want       Place
	}{
		{"", "Engineer", PlaceUnknown},
		{"Remote", "Engineer", PlaceUnknown},
		{"Remote job", "Engineer", PlaceUnknown},
		{"Worldwide", "Engineer", PlaceWorldwide},
		{"Any Location", "Engineer", PlaceWorldwide},
		{"Remote - International", "Engineer", PlaceWorldwide},
		{"APAC; CIS & CEE; LATAM", "Engineer", PlaceHome},
		{"Argentina; Armenia; Kazakhstan; Uzbekistan", "Engineer", PlaceHome},
		{"Kazakhstan and 147 other countries", "Engineer", PlaceHome},
		{"Uzbekistan and 3 other countries", "Engineer", PlaceExcluded},
		{"Home Based - EMEA", "Engineer", PlaceRegion},
		{"US/EU - Remote", "Engineer", PlaceRegion},
		{"Remote (UTC-3 to UTC+3)", "Engineer", PlaceTimezone},
		{"UTC-8 to UTC-5", "Engineer", PlaceExcluded},
		{"Remote - US", "Engineer", PlaceExcluded},
		{"US Only", "Engineer", PlaceExcluded},
		{"Remote, Netherlands", "Engineer", PlaceExcluded},
		{"Berlin, Germany", "Engineer", PlaceExcluded},
		{"Canada (Remote); United States (Remote)", "Engineer", PlaceExcluded},
		{"Remote job, Spain", "Engineer (100% remote Worldwide)", PlaceWorldwide},
	}
	for _, c := range cases {
		got, label := Locate(job.Job{Location: c.loc, Title: c.title}, p)
		if got != c.want {
			t.Errorf("Locate(%q, %q) = %v (%s), want %v", c.loc, c.title, got, label, c.want)
		}
	}
}

func remoteJob(title, desc string) job.Job {
	return job.Job{
		Title:       title,
		Company:     "Acme",
		Location:    "Worldwide",
		Remote:      job.RemoteYes,
		Employment:  job.Contract,
		PostedAt:    now.Add(-48 * time.Hour),
		Description: desc,
	}
}

func TestScreen(t *testing.T) {
	p := exampleProfile(t)
	base := remoteJob("Senior Full-Stack Engineer", "")
	cases := []struct {
		name   string
		edit   func(*job.Job)
		prefix string
	}{
		{"passes", func(*job.Job) {}, ""},
		{"excluded title", func(j *job.Job) { j.Title = "Engineering Manager" }, "title: manager"},
		{"not engineering", func(j *job.Job) { j.Title = "Office Assistant" }, "not an engineering title"},
		{"multi-role reads description", func(j *job.Job) {
			j.Title, j.MultiRole, j.Description = "Acme | Several roles | REMOTE", true, "We need a backend engineer."
		}, ""},
		{"old", func(j *job.Job) { j.PostedAt = now.Add(-40 * 24 * time.Hour) }, "older than"},
		{"internship", func(j *job.Job) { j.Employment = job.Internship }, "internship"},
		{"on-site", func(j *job.Job) { j.Remote = job.RemoteNo }, "not remote"},
		{"hybrid in location", func(j *job.Job) { j.Remote, j.Location = job.RemoteUnknown, "Hybrid - London" }, "not remote"},
		{"location", func(j *job.Job) { j.Location = "US Only" }, "location: US Only"},
		{"timezones far away", func(j *job.Job) { j.TimezoneOffsets = []float64{-8, -7, -5} }, "timezones"},
		{"timezones near", func(j *job.Job) { j.TimezoneOffsets = []float64{3, 4} }, ""},
		{"pay below floor", func(j *job.Job) { j.PayMaxHourly = 8 }, "pay about $8/h"},
		{"pay above floor", func(j *job.Job) { j.PayMinHourly, j.PayMaxHourly = 20, 40 }, ""},
	}
	for _, c := range cases {
		j := base
		c.edit(&j)
		got := Screen(j, p, now)
		if c.prefix == "" && got != "" || !strings.HasPrefix(got, c.prefix) {
			t.Errorf("%s: Screen = %q, want prefix %q", c.name, got, c.prefix)
		}
	}

	p.IncludeFullTime = false
	j := base
	j.Employment = job.FullTime
	if got := Screen(j, p, now); got != "full-time" {
		t.Errorf("full-time excluded: Screen = %q", got)
	}
}

func TestEvaluateRestrictions(t *testing.T) {
	p := exampleProfile(t)
	rejected := []string{
		"Candidates must be based in the United States.",
		"You need to have the right to work in the UK.",
		"Applicants must currently reside in the EU.",
		"This role is only open to candidates located in Germany.",
		"US citizens only, due to contract requirements.",
		"This is a W-2 position.",
		"An active security clearance is required.",
	}
	for _, text := range rejected {
		r := Evaluate(remoteJob("Full-Stack Engineer", "We use React and Go. "+text), p, now)
		if r.Match || !strings.HasPrefix(r.Reason, "says: ") {
			t.Errorf("%q: got match=%v reason=%q, want a says: rejection", text, r.Match, r.Reason)
		}
	}
	kept := []string{
		"You must be based in Europe or Central Asia.",
		"You must be legally eligible to work in the country where you live.",
		"We hire independent contractors anywhere in the world.",
		"Experience with smart contracts is a plus.",
	}
	for _, text := range kept {
		r := Evaluate(remoteJob("Full-Stack Engineer", "We use React and Go. "+text), p, now)
		if !r.Match {
			t.Errorf("%q: rejected with %q", text, r.Reason)
		}
	}
}

func TestEvaluateScoring(t *testing.T) {
	p := exampleProfile(t)

	r := Evaluate(remoteJob("Senior React Full-Stack Developer", "TypeScript, Node.js, Docker and AWS. Async team."), p, now)
	if !r.Match {
		t.Fatalf("strong posting rejected: %s", r.Reason)
	}
	labels := strings.Join(r.Labels, " | ")
	for _, want := range []string{"stack: full-stack, react", "contract", "worldwide", "async"} {
		if !strings.Contains(labels, want) {
			t.Errorf("labels %q lack %q", labels, want)
		}
	}

	weak := remoteJob("Software Engineer", "We write Java.")
	weak.Employment, weak.Location = job.FullTime, "Remote"
	if r := Evaluate(weak, p, now); r.Match || r.Reason != "no stack keywords" {
		t.Errorf("weak posting: match=%v reason=%q", r.Match, r.Reason)
	}

	thin := remoteJob("Software Engineer", "Some Docker.")
	thin.Employment, thin.Location = job.FullTime, "Remote"
	if r := Evaluate(thin, p, now); r.Match || !strings.HasPrefix(r.Reason, "score ") {
		t.Errorf("thin posting: match=%v reason=%q", r.Match, r.Reason)
	}

	caution := Evaluate(remoteJob("Backend Engineer", "Go, Postgres, Docker. You will work US Eastern hours with the team."), p, now)
	if !caution.Match || caution.Warning == "" {
		t.Errorf("caution: match=%v warning=%q", caution.Match, caution.Warning)
	}

	goTerm := Evaluate(remoteJob("Backend Engineer", "We ship Go services. Go-to-market is not your job."), p, now)
	if !strings.Contains(strings.Join(goTerm.Labels, " "), "go") {
		t.Errorf("Go keyword not found: %v", goTerm.Labels)
	}
	if hits := p.Keywords.Match("Our go-to-market team"); len(hits) != 0 {
		t.Errorf("go-to-market matched keywords %v", hits)
	}
}
