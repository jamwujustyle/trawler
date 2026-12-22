package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
)

// serve answers each request path (with its query) from routes, so a test
// fails loudly when a source calls an unexpected URL.
func serve(t *testing.T, routes map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.RequestURI()]
		if !ok {
			t.Errorf("unexpected request %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func fetch(t *testing.T, s Source) []job.Job {
	t.Helper()
	jobs, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestGreenhouse(t *testing.T) {
	srv := serve(t, map[string]string{
		"/v1/boards/acme/jobs": `{"jobs":[{"id":7,"title":" Backend Engineer ","absolute_url":"https://job-boards.greenhouse.io/acme/jobs/7",
			"first_published":"2026-12-16T04:49:42-05:00","updated_at":"2026-12-21T12:00:00-05:00","location":{"name":"Remote - EMEA"}}]}`,
		"/v1/boards/acme/jobs/7": `{"content":"&lt;p&gt;Go &amp;amp; Postgres&lt;/p&gt;"}`,
	})
	jobs := fetch(t, &Greenhouse{C: NewClient(), Company: "Acme", Slug: "acme", Base: srv.URL})
	if len(jobs) != 1 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	j := jobs[0]
	if j.Key() != "greenhouse:acme:7" || j.Title != "Backend Engineer" || j.Location != "Remote - EMEA" || j.Description != "" {
		t.Errorf("unexpected job %+v", j)
	}
	if want := time.Date(2026, 12, 16, 9, 49, 42, 0, time.UTC); !j.PostedAt.Equal(want) {
		t.Errorf("PostedAt = %v, want %v", j.PostedAt, want)
	}
	desc, err := j.Detail(context.Background())
	if err != nil || desc != "Go & Postgres" {
		t.Errorf("Detail = %q, %v", desc, err)
	}
}

func TestLever(t *testing.T) {
	srv := serve(t, map[string]string{
		"/v0/postings/acme?mode=json": `[{"id":"abc","text":"DevOps Engineer","hostedUrl":"https://jobs.lever.co/acme/abc","createdAt":1797504001179,
			"workplaceType":"remote","categories":{"commitment":"Contract","location":"Prague","allLocations":["Prague","Remote - Europe"]},
			"descriptionPlain":"Terraform.","lists":[{"text":"You bring","content":"<li>Kubernetes</li>"}],"additionalPlain":"Paid via Deel.",
			"salaryRange":{"min":40,"max":60,"currency":"USD","interval":"per-hour-wage"}}]`,
	})
	j := fetch(t, &Lever{C: NewClient(), Company: "Acme", Slug: "acme", Base: srv.URL})[0]
	if j.Remote != job.RemoteYes || j.Employment != job.Contract || j.Location != "Prague; Remote - Europe" {
		t.Errorf("unexpected job %+v", j)
	}
	if !strings.Contains(j.Description, "Kubernetes") || !strings.Contains(j.Description, "Deel") {
		t.Errorf("description %q", j.Description)
	}
	if j.PayMinHourly != 40 || j.PayMaxHourly != 60 || j.PayText != "USD 40–60 per hour" {
		t.Errorf("pay %v–%v %q", j.PayMinHourly, j.PayMaxHourly, j.PayText)
	}
}

func TestAshby(t *testing.T) {
	srv := serve(t, map[string]string{
		"/posting-api/job-board/acme?includeCompensation=true": `{"jobs":[
			{"id":"1","title":"Full-Stack Engineer","employmentType":"FullTime","location":"Remote","secondaryLocations":[{"location":"Ireland"}],
			 "publishedAt":"2026-12-04T10:32:40.100+00:00","isListed":true,"isRemote":true,"workplaceType":"Remote","jobUrl":"https://jobs.ashbyhq.com/acme/1",
			 "descriptionPlain":"React.","compensation":{"compensationTierSummary":"€54K – €105K","summaryComponents":[
				{"compensationType":"EquityPercentage","interval":"NONE","currencyCode":null,"minValue":null,"maxValue":null},
				{"compensationType":"Salary","interval":"1 YEAR","currencyCode":"EUR","minValue":54000,"maxValue":105000}]}},
			{"id":"2","title":"Hidden","isListed":false}]}`,
	})
	jobs := fetch(t, &Ashby{C: NewClient(), Company: "Acme", Slug: "acme", Base: srv.URL})
	if len(jobs) != 1 {
		t.Fatalf("got %d jobs, want unlisted ones skipped", len(jobs))
	}
	j := jobs[0]
	if j.Location != "Remote; Ireland" || j.Employment != job.FullTime || j.Remote != job.RemoteYes || j.PayText != "€54K – €105K" {
		t.Errorf("unexpected job %+v", j)
	}
	if j.PayMinHourly < 29 || j.PayMinHourly > 31 {
		t.Errorf("PayMinHourly = %v, want about 30", j.PayMinHourly)
	}
}

func TestRecruitee(t *testing.T) {
	srv := serve(t, map[string]string{
		"/api/offers/": `{"offers":[{"id":5,"title":"Frontend Developer (Worldwide)","location":"Remote job","country":"Spain","remote":true,
			"careers_url":"https://careers.acme.com/o/frontend","published_at":"2026-11-30 08:31:31 UTC","employment_type_code":"parttime_permanent",
			"description":"<p>Vue</p>","requirements":"<p>TypeScript</p>","salary":{"min":"3000","max":null,"period":"month","currency":"EUR"}}]}`,
	})
	j := fetch(t, &Recruitee{C: NewClient(), Company: "Acme", Slug: "acme", Base: srv.URL + "%.0s"})[0]
	if j.Location != "Remote job" || j.Remote != job.RemoteYes || j.Employment != job.PartTime || j.Description != "Vue\n\nTypeScript" {
		t.Errorf("unexpected job %+v", j)
	}
	if want := time.Date(2026, 11, 30, 8, 31, 31, 0, time.UTC); !j.PostedAt.Equal(want) {
		t.Errorf("PostedAt = %v", j.PostedAt)
	}
	if j.PayText != "from EUR 3k per month" {
		t.Errorf("PayText = %q", j.PayText)
	}
}

func TestPersonio(t *testing.T) {
	srv := serve(t, map[string]string{
		"/xml": `<?xml version="1.0" encoding="UTF-8"?><workzag-jobs><position><id>42</id><office>Remote</office>
			<additionalOffices><office>Berlin</office></additionalOffices><name>Backend Engineer</name>
			<jobDescriptions><jobDescription><name>Tasks</name><value><![CDATA[<p>Go services</p>]]></value></jobDescription></jobDescriptions>
			<employmentType>permanent</employmentType><schedule>part-time</schedule><createdAt>2026-12-03T16:55:27+00:00</createdAt></position></workzag-jobs>`,
	})
	j := fetch(t, &Personio{C: NewClient(), Company: "Acme", Slug: "acme", Base: srv.URL + "%.0s"})[0]
	if j.ID != "42" || j.Location != "Remote; Berlin" || j.Remote != job.RemoteYes || j.Employment != job.PartTime {
		t.Errorf("unexpected job %+v", j)
	}
	if !strings.Contains(j.Description, "Go services") || j.URL != srv.URL+"/job/42" {
		t.Errorf("description %q url %q", j.Description, j.URL)
	}
}

func TestBoards(t *testing.T) {
	srv := serve(t, map[string]string{
		"/api/remote-jobs": `{"jobs":[{"id":1,"url":"https://remotive.com/x-1","title":"Backend Developer","company_name":"Co","job_type":"contract",
			"publication_date":"2026-12-18T17:17:18","candidate_required_location":"Worldwide","salary":"$50/h","description":"<p>Go</p>"}]}`,
		"/api": `[{"legal":"API terms"},{"id":"99","epoch":1797828009,"company":"Co","position":"DevOps Engineer","tags":["devops","contract"],
			"location":"Worldwide","salary_min":52000,"salary_max":0,"url":"https://remoteOK.com/remote-jobs/99","description":"k8s"}]`,
		"/api/jobs?count=100&industry=engineering": `{"jobs":[{"id":3,"url":"https://jobicy.com/jobs/3","jobTitle":"Frontend &amp; UI Engineer",
			"companyName":"Co","jobType":["Part-Time"],"jobGeo":"Anywhere","pubDate":"2026-12-21T10:49:57+00:00","jobDescription":"React",
			"salaryMin":30,"salaryMax":45,"salaryCurrency":"USD","salaryPeriod":"hourly"}]}`,
	})
	c := NewClient()
	rm := fetch(t, &Remotive{C: c, Base: srv.URL})[0]
	if rm.Via != "Remotive" || rm.Employment != job.Contract || rm.PayText != "$50/h" || rm.Description != "Go" {
		t.Errorf("remotive %+v", rm)
	}
	ok := fetch(t, &RemoteOK{C: c, Base: srv.URL})
	if len(ok) != 1 || ok[0].ID != "99" || ok[0].Employment != job.Contract || ok[0].PayMinHourly != 25 {
		t.Errorf("remoteok %+v", ok)
	}
	jc := fetch(t, &Jobicy{C: c, Base: srv.URL})[0]
	if jc.Title != "Frontend & UI Engineer" || jc.Employment != job.PartTime || jc.PayMaxHourly != 45 {
		t.Errorf("jobicy %+v", jc)
	}
}

func TestHimalayas(t *testing.T) {
	fresh := time.Now().Add(-time.Hour).Unix()
	stale := time.Now().Add(-60 * 24 * time.Hour).Unix()
	page := func(pub int64, n int) string {
		var items []string
		for i := 0; i < n; i++ {
			items = append(items, `{"title":"Full Stack Engineer","companyName":"Co","employmentType":"Contractor","locationRestrictions":["Kazakhstan","Uzbekistan"],
				"timezoneRestrictions":[3,4,5],"pubDate":`+itoa(pub)+`,"guid":"https://himalayas.app/companies/co/jobs/`+itoa(pub)+"-"+itoa(int64(i))+`","description":"<p>React</p>",
				"minSalary":2000,"maxSalary":3000,"salaryPeriod":"monthly","currency":"USD"}`)
		}
		return `{"jobs":[` + strings.Join(items, ",") + `]}`
	}
	srv := serve(t, map[string]string{
		"/jobs/api/search?country=Kazakhstan&page=1&q=full+stack&sort=recent": page(fresh, 20),
		"/jobs/api/search?country=Kazakhstan&page=2&q=full+stack&sort=recent": page(stale, 20),
	})
	s := &Himalayas{C: NewClient(), Base: srv.URL, Country: "Kazakhstan", Queries: []string{"full stack"}, MaxAge: 30 * 24 * time.Hour, Pause: time.Millisecond}
	jobs := fetch(t, s)
	if len(jobs) != 20 {
		t.Fatalf("got %d jobs, want the 20 fresh ones and paging to stop at stale ones", len(jobs))
	}
	j := jobs[0]
	if j.Location != "Kazakhstan and 1 other countries" || j.Employment != job.Contract || len(j.TimezoneOffsets) != 3 || j.PayText != "USD 2k–3k per month" {
		t.Errorf("unexpected job %+v", j)
	}
}

func TestHackerNews(t *testing.T) {
	srv := serve(t, map[string]string{
		"/api/v1/search_by_date?tags=story,author_whoishiring&hitsPerPage=10": `{"hits":[
			{"objectID":"100","title":"Ask HN: Who wants to be hired? (December 2026)"},
			{"objectID":"101","title":"Ask HN: Who is hiring? (December 2026)"}]}`,
		"/api/v1/search?tags=comment,story_101&hitsPerPage=1000": `{"hits":[
			{"objectID":"1","parent_id":101,"created_at":"2026-12-02T10:00:00Z","comment_text":"Acme | Backend Engineer | REMOTE (Worldwide) | Contract<p>We use Go."},
			{"objectID":"2","parent_id":101,"created_at":"2026-12-02T11:00:00Z","comment_text":"Beta | Frontend Engineer | Onsite in Paris<p>React."},
			{"objectID":"3","parent_id":101,"created_at":"2026-12-02T12:00:00Z","comment_text":"SEEKING WORK | Remote | Go developer"},
			{"objectID":"4","parent_id":1,"created_at":"2026-12-02T13:00:00Z","comment_text":"Is this still open?"}]}`,
	})
	jobs := fetch(t, &HackerNews{C: NewClient(), Base: srv.URL})
	if len(jobs) != 2 {
		t.Fatalf("got %d jobs, want replies and job seekers skipped", len(jobs))
	}
	a, b := jobs[0], jobs[1]
	if a.Company != "Acme" || a.Remote != job.RemoteYes || a.Employment != job.Contract || a.Location != "REMOTE (Worldwide)" || !a.MultiRole {
		t.Errorf("first post %+v", a)
	}
	if a.URL != "https://news.ycombinator.com/item?id=1" || !strings.Contains(a.Description, "We use Go.") {
		t.Errorf("first post url %q description %q", a.URL, a.Description)
	}
	if b.Remote != job.RemoteNo {
		t.Errorf("on-site post marked %v", b.Remote)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
