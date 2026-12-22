package source

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
)

// HackerNews reads the top-level comments of the latest "Ask HN: Who is
// hiring?" thread. Each comment is one company's post; its first line is
// usually "Company | Role | Location | ...".
type HackerNews struct {
	C    *Client
	Base string
}

func (s *HackerNews) ID() string                 { return "hn" }
func (s *HackerNews) MinInterval() time.Duration { return 6 * time.Hour }

var (
	reHNPlace  = regexp.MustCompile(`(?i)remote|on-?site|hybrid|in[- ]office|worldwide|anywhere|global|europe|emea|\b(?:eu|us|usa|uk|utc|gmt|cet|est|pst)\b`)
	reHNRemote = regexp.MustCompile(`(?i)\bremote\b`)
	reHNNo     = regexp.MustCompile(`(?i)\bno\s+remote\b|\bnot\s+remote\b`)
	reHNFirst  = regexp.MustCompile(`(?is)^(.*?)(?:<p>|\n)`)
	reHNSeeker = regexp.MustCompile(`(?i)^\W*seeking\s+work\b`)
)

func (s *HackerNews) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://hn.algolia.com"
	}
	var stories struct {
		Hits []struct {
			ID    string `json:"objectID"`
			Title string `json:"title"`
		} `json:"hits"`
	}
	if err := s.C.getJSON(ctx, base+"/api/v1/search_by_date?tags=story,author_whoishiring&hitsPerPage=10", &stories); err != nil {
		return nil, err
	}
	story := ""
	for _, h := range stories.Hits {
		if strings.HasPrefix(h.Title, "Ask HN: Who is hiring?") {
			story = h.ID
			break
		}
	}
	if story == "" {
		return nil, nil
	}
	var comments struct {
		Hits []struct {
			ID        string `json:"objectID"`
			ParentID  int64  `json:"parent_id"`
			CreatedAt string `json:"created_at"`
			Text      string `json:"comment_text"`
		} `json:"hits"`
	}
	if err := s.C.getJSON(ctx, base+"/api/v1/search?tags=comment,story_"+story+"&hitsPerPage=1000", &comments); err != nil {
		return nil, err
	}
	var jobs []job.Job
	for _, c := range comments.Hits {
		if strconv.FormatInt(c.ParentID, 10) != story || strings.TrimSpace(c.Text) == "" {
			continue
		}
		if reHNSeeker.MatchString(job.Text(c.Text)) {
			continue
		}
		jobs = append(jobs, hnJob(s.ID(), c.ID, c.Text, c.CreatedAt))
	}
	return jobs, nil
}

func hnJob(source, id, html, created string) job.Job {
	first := html
	if m := reHNFirst.FindStringSubmatch(html); m != nil {
		first = m[1]
	}
	first = job.Text(first)
	parts := strings.Split(first, "|")
	var places []string
	for _, p := range parts[1:] {
		if reHNPlace.MatchString(p) {
			places = append(places, strings.TrimSpace(p))
		}
	}
	j := job.Job{
		Source:      source,
		Via:         "Hacker News",
		ID:          id,
		Company:     job.Truncate(parts[0], 60),
		Title:       job.Truncate(first, 160),
		Location:    strings.Join(places, "; "),
		URL:         "https://news.ycombinator.com/item?id=" + id,
		PostedAt:    parseTime([]string{time.RFC3339}, created),
		Description: job.Text(html),
		MultiRole:   true,
	}
	// Remote posts on HN say so in the first line; the rest are on-site.
	j.Remote = job.RemoteNo
	if reHNRemote.MatchString(first) && !reHNNo.MatchString(first) {
		j.Remote = job.RemoteYes
	}
	for _, p := range parts[1:] {
		if e := job.ParseEmployment(p); e != job.EmploymentUnknown {
			j.Employment = e
			break
		}
	}
	return j
}
