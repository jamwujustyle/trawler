package source

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
)

// Remotive asks API users to link back to the Remotive URL, name Remotive as
// the source and poll at most four times a day.
type Remotive struct {
	C    *Client
	Base string
}

func (s *Remotive) ID() string                 { return "remotive" }
func (s *Remotive) MinInterval() time.Duration { return 6 * time.Hour }

func (s *Remotive) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://remotive.com"
	}
	var resp struct {
		Jobs []struct {
			ID          int64  `json:"id"`
			URL         string `json:"url"`
			Title       string `json:"title"`
			Company     string `json:"company_name"`
			JobType     string `json:"job_type"`
			Published   string `json:"publication_date"`
			Location    string `json:"candidate_required_location"`
			Salary      string `json:"salary"`
			Description string `json:"description"`
		} `json:"jobs"`
	}
	if err := s.C.getJSON(ctx, base+"/api/remote-jobs", &resp); err != nil {
		return nil, err
	}
	jobs := make([]job.Job, 0, len(resp.Jobs))
	for _, r := range resp.Jobs {
		jobs = append(jobs, job.Job{
			Source:      s.ID(),
			Via:         "Remotive",
			ID:          strconv.FormatInt(r.ID, 10),
			Company:     r.Company,
			Title:       strings.TrimSpace(r.Title),
			Location:    r.Location,
			Remote:      job.RemoteYes,
			Employment:  job.ParseEmployment(r.JobType),
			URL:         r.URL,
			PostedAt:    parseTime([]string{"2006-01-02T15:04:05", time.RFC3339}, r.Published),
			Description: job.Text(r.Description),
			PayText:     strings.TrimSpace(r.Salary),
		})
	}
	return jobs, nil
}

// RemoteOK asks API users to link back to the Remote OK URL and name
// Remote OK as the source.
type RemoteOK struct {
	C    *Client
	Base string
}

func (s *RemoteOK) ID() string                 { return "remoteok" }
func (s *RemoteOK) MinInterval() time.Duration { return time.Hour }

func (s *RemoteOK) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://remoteok.com"
	}
	var resp []struct {
		ID          flexFloat `json:"id"`
		Epoch       int64     `json:"epoch"`
		Company     string    `json:"company"`
		Position    string    `json:"position"`
		Tags        []string  `json:"tags"`
		Location    string    `json:"location"`
		SalaryMin   flexFloat `json:"salary_min"`
		SalaryMax   flexFloat `json:"salary_max"`
		URL         string    `json:"url"`
		Description string    `json:"description"`
	}
	if err := s.C.getJSON(ctx, base+"/api", &resp); err != nil {
		return nil, err
	}
	jobs := make([]job.Job, 0, len(resp))
	for _, r := range resp {
		if r.Position == "" || r.ID == 0 {
			continue
		}
		j := job.Job{
			Source:      s.ID(),
			Via:         "Remote OK",
			ID:          strconv.FormatFloat(float64(r.ID), 'f', -1, 64),
			Company:     r.Company,
			Title:       strings.TrimSpace(r.Position),
			Location:    r.Location,
			Remote:      job.RemoteYes,
			Employment:  tagEmployment(r.Tags),
			URL:         r.URL,
			Description: job.Text(r.Description),
		}
		if r.Epoch > 0 {
			j.PostedAt = time.Unix(r.Epoch, 0).UTC()
		}
		j.PayMinHourly, j.PayMaxHourly, j.PayText = hourlyRange(float64(r.SalaryMin), float64(r.SalaryMax), "USD", "year")
		jobs = append(jobs, j)
	}
	return jobs, nil
}

func tagEmployment(tags []string) job.Employment {
	for _, t := range tags {
		switch strings.ToLower(t) {
		case "contract", "contractor", "freelance", "part time", "part-time", "parttime", "internship":
			return job.ParseEmployment(t)
		}
	}
	return job.EmploymentUnknown
}

// Jobicy asks API users to credit Jobicy with a link and send applicants to
// the original job URL.
type Jobicy struct {
	C    *Client
	Base string
}

func (s *Jobicy) ID() string                 { return "jobicy" }
func (s *Jobicy) MinInterval() time.Duration { return 3 * time.Hour }

func (s *Jobicy) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://jobicy.com"
	}
	var resp struct {
		Jobs []struct {
			ID          int64     `json:"id"`
			URL         string    `json:"url"`
			Title       string    `json:"jobTitle"`
			Company     string    `json:"companyName"`
			JobType     []string  `json:"jobType"`
			Geo         string    `json:"jobGeo"`
			PubDate     string    `json:"pubDate"`
			Description string    `json:"jobDescription"`
			SalaryMin   flexFloat `json:"salaryMin"`
			SalaryMax   flexFloat `json:"salaryMax"`
			Currency    string    `json:"salaryCurrency"`
			Period      string    `json:"salaryPeriod"`
		} `json:"jobs"`
	}
	if err := s.C.getJSON(ctx, base+"/api/jobs?count=100&industry=engineering", &resp); err != nil {
		return nil, err
	}
	jobs := make([]job.Job, 0, len(resp.Jobs))
	for _, r := range resp.Jobs {
		j := job.Job{
			Source:      s.ID(),
			Via:         "Jobicy",
			ID:          strconv.FormatInt(r.ID, 10),
			Company:     r.Company,
			Title:       job.Text(r.Title),
			Location:    r.Geo,
			Remote:      job.RemoteYes,
			Employment:  job.ParseEmployment(strings.Join(r.JobType, " ")),
			URL:         r.URL,
			PostedAt:    parseTime([]string{time.RFC3339}, r.PubDate),
			Description: job.Text(r.Description),
		}
		j.PayMinHourly, j.PayMaxHourly, j.PayText = hourlyRange(float64(r.SalaryMin), float64(r.SalaryMax), r.Currency, r.Period)
		jobs = append(jobs, j)
	}
	return jobs, nil
}

// Himalayas searches for jobs open to residents of Country, newest first,
// one search per query.
type Himalayas struct {
	C       *Client
	Base    string
	Country string
	Queries []string
	MaxAge  time.Duration
	Pages   int
	Pause   time.Duration
}

func (s *Himalayas) ID() string                 { return "himalayas" }
func (s *Himalayas) MinInterval() time.Duration { return time.Hour }

type himalayasJob struct {
	Title        string    `json:"title"`
	Company      string    `json:"companyName"`
	Employment   string    `json:"employmentType"`
	MinSalary    flexFloat `json:"minSalary"`
	MaxSalary    flexFloat `json:"maxSalary"`
	SalaryPeriod string    `json:"salaryPeriod"`
	Currency     string    `json:"currency"`
	Locations    []string  `json:"locationRestrictions"`
	Timezones    []float64 `json:"timezoneRestrictions"`
	PubDate      int64     `json:"pubDate"`
	GUID         string    `json:"guid"`
	Description  string    `json:"description"`
}

func (s *Himalayas) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://himalayas.app"
	}
	pages := s.Pages
	if pages == 0 {
		pages = 3
	}
	pause := s.Pause
	if pause == 0 {
		pause = 400 * time.Millisecond
	}
	cutoff := time.Now().Add(-s.MaxAge)
	seen := map[string]bool{}
	var jobs []job.Job
	for _, q := range s.Queries {
		for page := 1; page <= pages; page++ {
			params := url.Values{"q": {q}, "sort": {"recent"}, "page": {strconv.Itoa(page)}}
			if s.Country != "" {
				params.Set("country", s.Country)
			}
			var resp struct {
				Jobs []himalayasJob `json:"jobs"`
			}
			if err := s.C.getJSON(ctx, base+"/jobs/api/search?"+params.Encode(), &resp); err != nil {
				return nil, err
			}
			stale := false
			for _, r := range resp.Jobs {
				posted := time.Unix(r.PubDate, 0).UTC()
				if s.MaxAge > 0 && posted.Before(cutoff) {
					stale = true
					continue
				}
				if r.GUID == "" || seen[r.GUID] {
					continue
				}
				seen[r.GUID] = true
				jobs = append(jobs, s.toJob(r, posted))
			}
			if stale || len(resp.Jobs) < 20 {
				break
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(pause):
			}
		}
	}
	return jobs, nil
}

func (s *Himalayas) toJob(r himalayasJob, posted time.Time) job.Job {
	loc := "Worldwide"
	if len(r.Locations) > 0 {
		loc = strings.Join(r.Locations[:min(len(r.Locations), 4)], ", ")
		for _, l := range r.Locations {
			if s.Country != "" && strings.EqualFold(l, s.Country) {
				loc = l + " only"
				if len(r.Locations) > 1 {
					loc = fmt.Sprintf("%s and %d other countries", l, len(r.Locations)-1)
				}
				break
			}
		}
	}
	j := job.Job{
		Source:          s.ID(),
		Via:             "Himalayas",
		ID:              r.GUID,
		Company:         r.Company,
		Title:           strings.TrimSpace(r.Title),
		Location:        loc,
		Remote:          job.RemoteYes,
		Employment:      job.ParseEmployment(r.Employment),
		URL:             r.GUID,
		PostedAt:        posted,
		Description:     job.Text(r.Description),
		TimezoneOffsets: r.Timezones,
	}
	j.PayMinHourly, j.PayMaxHourly, j.PayText = hourlyRange(float64(r.MinSalary), float64(r.MaxSalary), r.Currency, r.SalaryPeriod)
	return j
}
