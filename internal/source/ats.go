package source

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
)

type Greenhouse struct {
	C       *Client
	Company string
	Slug    string
	Base    string
}

func (s *Greenhouse) ID() string                 { return "greenhouse:" + s.Slug }
func (s *Greenhouse) MinInterval() time.Duration { return 0 }

func (s *Greenhouse) base() string {
	if s.Base != "" {
		return s.Base
	}
	return "https://boards-api.greenhouse.io"
}

func (s *Greenhouse) Fetch(ctx context.Context) ([]job.Job, error) {
	var resp struct {
		Jobs []struct {
			ID             int64  `json:"id"`
			Title          string `json:"title"`
			AbsoluteURL    string `json:"absolute_url"`
			FirstPublished string `json:"first_published"`
			UpdatedAt      string `json:"updated_at"`
			Location       struct {
				Name string `json:"name"`
			} `json:"location"`
		} `json:"jobs"`
	}
	board := s.base() + "/v1/boards/" + url.PathEscape(s.Slug) + "/jobs"
	if err := s.C.getJSON(ctx, board, &resp); err != nil {
		return nil, err
	}
	jobs := make([]job.Job, 0, len(resp.Jobs))
	for _, r := range resp.Jobs {
		posted := r.FirstPublished
		if posted == "" {
			posted = r.UpdatedAt
		}
		detail := board + "/" + strconv.FormatInt(r.ID, 10)
		jobs = append(jobs, job.Job{
			Source:   s.ID(),
			Via:      "Greenhouse",
			ID:       strconv.FormatInt(r.ID, 10),
			Company:  s.Company,
			Title:    strings.TrimSpace(r.Title),
			Location: r.Location.Name,
			URL:      r.AbsoluteURL,
			PostedAt: parseTime([]string{time.RFC3339}, posted),
			Detail: func(ctx context.Context) (string, error) {
				var d struct {
					Content string `json:"content"`
				}
				if err := s.C.getJSON(ctx, detail, &d); err != nil {
					return "", err
				}
				return job.Text(d.Content), nil
			},
		})
	}
	return jobs, nil
}

type Lever struct {
	C       *Client
	Company string
	Slug    string
	Base    string
}

func (s *Lever) ID() string                 { return "lever:" + s.Slug }
func (s *Lever) MinInterval() time.Duration { return 0 }

func (s *Lever) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://api.lever.co"
	}
	var resp []struct {
		ID         string `json:"id"`
		Text       string `json:"text"`
		HostedURL  string `json:"hostedUrl"`
		CreatedAt  int64  `json:"createdAt"`
		Workplace  string `json:"workplaceType"`
		Categories struct {
			Commitment   string   `json:"commitment"`
			Location     string   `json:"location"`
			AllLocations []string `json:"allLocations"`
		} `json:"categories"`
		DescriptionPlain string `json:"descriptionPlain"`
		AdditionalPlain  string `json:"additionalPlain"`
		Lists            []struct {
			Text    string `json:"text"`
			Content string `json:"content"`
		} `json:"lists"`
		SalaryRange *struct {
			Min      flexFloat `json:"min"`
			Max      flexFloat `json:"max"`
			Currency string    `json:"currency"`
			Interval string    `json:"interval"`
		} `json:"salaryRange"`
	}
	if err := s.C.getJSON(ctx, base+"/v0/postings/"+url.PathEscape(s.Slug)+"?mode=json", &resp); err != nil {
		return nil, err
	}
	jobs := make([]job.Job, 0, len(resp))
	for _, r := range resp {
		loc := r.Categories.Location
		if len(r.Categories.AllLocations) > 0 {
			loc = strings.Join(r.Categories.AllLocations, "; ")
		}
		var desc strings.Builder
		desc.WriteString(r.DescriptionPlain)
		for _, l := range r.Lists {
			desc.WriteString("\n\n" + l.Text + "\n" + job.Text(l.Content))
		}
		desc.WriteString("\n\n" + r.AdditionalPlain)
		j := job.Job{
			Source:      s.ID(),
			Via:         "Lever",
			ID:          r.ID,
			Company:     s.Company,
			Title:       strings.TrimSpace(r.Text),
			Location:    loc,
			Remote:      workplace(r.Workplace),
			Employment:  job.ParseEmployment(r.Categories.Commitment),
			URL:         r.HostedURL,
			Description: strings.TrimSpace(desc.String()),
		}
		if r.CreatedAt > 0 {
			j.PostedAt = time.UnixMilli(r.CreatedAt).UTC()
		}
		if sr := r.SalaryRange; sr != nil {
			j.PayMinHourly, j.PayMaxHourly, j.PayText = hourlyRange(float64(sr.Min), float64(sr.Max), sr.Currency, sr.Interval)
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

func workplace(s string) job.Remote {
	switch strings.ToLower(strings.ReplaceAll(s, "-", "")) {
	case "remote":
		return job.RemoteYes
	case "hybrid", "onsite":
		return job.RemoteNo
	}
	return job.RemoteUnknown
}

type Ashby struct {
	C       *Client
	Company string
	Slug    string
	Base    string
}

func (s *Ashby) ID() string                 { return "ashby:" + s.Slug }
func (s *Ashby) MinInterval() time.Duration { return 0 }

func (s *Ashby) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://api.ashbyhq.com"
	}
	var resp struct {
		Jobs []struct {
			ID                 string `json:"id"`
			Title              string `json:"title"`
			EmploymentType     string `json:"employmentType"`
			Location           string `json:"location"`
			SecondaryLocations []struct {
				Location string `json:"location"`
			} `json:"secondaryLocations"`
			PublishedAt      string `json:"publishedAt"`
			IsListed         bool   `json:"isListed"`
			IsRemote         bool   `json:"isRemote"`
			WorkplaceType    string `json:"workplaceType"`
			JobURL           string `json:"jobUrl"`
			DescriptionPlain string `json:"descriptionPlain"`
			Compensation     *struct {
				Summary    string `json:"compensationTierSummary"`
				Components []struct {
					Type     string    `json:"compensationType"`
					Interval string    `json:"interval"`
					Currency string    `json:"currencyCode"`
					Min      flexFloat `json:"minValue"`
					Max      flexFloat `json:"maxValue"`
				} `json:"summaryComponents"`
			} `json:"compensation"`
		} `json:"jobs"`
	}
	if err := s.C.getJSON(ctx, base+"/posting-api/job-board/"+url.PathEscape(s.Slug)+"?includeCompensation=true", &resp); err != nil {
		return nil, err
	}
	jobs := make([]job.Job, 0, len(resp.Jobs))
	for _, r := range resp.Jobs {
		if !r.IsListed {
			continue
		}
		locs := []string{r.Location}
		for _, l := range r.SecondaryLocations {
			locs = append(locs, l.Location)
		}
		remote := workplace(r.WorkplaceType)
		if remote == job.RemoteUnknown && r.IsRemote {
			remote = job.RemoteYes
		}
		j := job.Job{
			Source:      s.ID(),
			Via:         "Ashby",
			ID:          r.ID,
			Company:     s.Company,
			Title:       strings.TrimSpace(r.Title),
			Location:    strings.Join(locs, "; "),
			Remote:      remote,
			Employment:  job.ParseEmployment(r.EmploymentType),
			URL:         r.JobURL,
			PostedAt:    parseTime([]string{time.RFC3339Nano, time.RFC3339}, r.PublishedAt),
			Description: r.DescriptionPlain,
		}
		if c := r.Compensation; c != nil {
			for _, comp := range c.Components {
				if comp.Type == "Salary" {
					j.PayMinHourly, j.PayMaxHourly, _ = hourlyRange(float64(comp.Min), float64(comp.Max), comp.Currency, comp.Interval)
				}
			}
			j.PayText = c.Summary
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

type Recruitee struct {
	C       *Client
	Company string
	Slug    string
	// Base is a format string with one %s for the slug.
	Base string
}

func (s *Recruitee) ID() string                 { return "recruitee:" + s.Slug }
func (s *Recruitee) MinInterval() time.Duration { return 0 }

func (s *Recruitee) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://%s.recruitee.com"
	}
	var resp struct {
		Offers []struct {
			ID             int64  `json:"id"`
			Title          string `json:"title"`
			Location       string `json:"location"`
			Country        string `json:"country"`
			Remote         bool   `json:"remote"`
			Hybrid         bool   `json:"hybrid"`
			OnSite         bool   `json:"on_site"`
			CareersURL     string `json:"careers_url"`
			PublishedAt    string `json:"published_at"`
			CreatedAt      string `json:"created_at"`
			EmploymentType string `json:"employment_type_code"`
			Description    string `json:"description"`
			Requirements   string `json:"requirements"`
			Salary         struct {
				Min      flexFloat `json:"min"`
				Max      flexFloat `json:"max"`
				Period   string    `json:"period"`
				Currency string    `json:"currency"`
			} `json:"salary"`
		} `json:"offers"`
	}
	if err := s.C.getJSON(ctx, fmt.Sprintf(base, s.Slug)+"/api/offers/", &resp); err != nil {
		return nil, err
	}
	layouts := []string{"2006-01-02 15:04:05 MST", time.RFC3339}
	jobs := make([]job.Job, 0, len(resp.Offers))
	for _, r := range resp.Offers {
		j := job.Job{
			Source:      s.ID(),
			Via:         "Recruitee",
			ID:          strconv.FormatInt(r.ID, 10),
			Company:     s.Company,
			Title:       strings.TrimSpace(r.Title),
			Employment:  job.ParseEmployment(r.EmploymentType),
			URL:         r.CareersURL,
			Description: job.Text(r.Description + "<br>" + r.Requirements),
		}
		switch {
		case r.Remote:
			j.Remote = job.RemoteYes
			j.Location = r.Location
		case r.Hybrid || r.OnSite:
			j.Remote = job.RemoteNo
			j.Location = strings.Trim(r.Location+", "+r.Country, ", ")
		default:
			j.Location = strings.Trim(r.Location+", "+r.Country, ", ")
		}
		posted := r.PublishedAt
		if posted == "" {
			posted = r.CreatedAt
		}
		j.PostedAt = parseTime(layouts, posted)
		j.PayMinHourly, j.PayMaxHourly, j.PayText = hourlyRange(float64(r.Salary.Min), float64(r.Salary.Max), r.Salary.Currency, r.Salary.Period)
		jobs = append(jobs, j)
	}
	return jobs, nil
}

type Personio struct {
	C       *Client
	Company string
	Slug    string
	// Base is a format string with one %s for the slug.
	Base string
}

func (s *Personio) ID() string                 { return "personio:" + s.Slug }
func (s *Personio) MinInterval() time.Duration { return 0 }

func (s *Personio) Fetch(ctx context.Context) ([]job.Job, error) {
	base := s.Base
	if base == "" {
		base = "https://%s.jobs.personio.de"
	}
	root := fmt.Sprintf(base, s.Slug)
	body, err := s.C.get(ctx, root+"/xml")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Positions []struct {
			ID         string   `xml:"id"`
			Office     string   `xml:"office"`
			Additional []string `xml:"additionalOffices>office"`
			Name       string   `xml:"name"`
			Employment string   `xml:"employmentType"`
			Schedule   string   `xml:"schedule"`
			CreatedAt  string   `xml:"createdAt"`
			Sections   []struct {
				Name  string `xml:"name"`
				Value string `xml:"value"`
			} `xml:"jobDescriptions>jobDescription"`
		} `xml:"position"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("personio %s: decode: %w", s.Slug, err)
	}
	jobs := make([]job.Job, 0, len(doc.Positions))
	for _, r := range doc.Positions {
		var desc strings.Builder
		for _, sec := range r.Sections {
			desc.WriteString(sec.Name + "\n" + job.Text(sec.Value) + "\n\n")
		}
		emp := job.ParseEmployment(r.Employment)
		if emp == job.EmploymentUnknown || emp == job.FullTime {
			if sched := job.ParseEmployment(r.Schedule); sched != job.EmploymentUnknown {
				emp = sched
			}
		}
		loc := strings.Join(append([]string{r.Office}, r.Additional...), "; ")
		j := job.Job{
			Source:      s.ID(),
			Via:         "Personio",
			ID:          strings.TrimSpace(r.ID),
			Company:     s.Company,
			Title:       strings.TrimSpace(r.Name),
			Location:    loc,
			Employment:  emp,
			URL:         root + "/job/" + strings.TrimSpace(r.ID),
			PostedAt:    parseTime([]string{time.RFC3339}, r.CreatedAt),
			Description: strings.TrimSpace(desc.String()),
		}
		if strings.Contains(strings.ToLower(loc), "remote") {
			j.Remote = job.RemoteYes
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}
