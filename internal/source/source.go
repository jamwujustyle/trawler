package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/jamwujustyle/trawler/internal/job"
	"github.com/jamwujustyle/trawler/internal/profile"
)

type Source interface {
	ID() string
	// MinInterval is how long to wait between fetches; some boards ask
	// callers to poll at most a few times a day.
	MinInterval() time.Duration
	Fetch(ctx context.Context) ([]job.Job, error)
}

type Client struct {
	HTTP      *http.Client
	UserAgent string
}

func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 90 * time.Second}, UserAgent: "trawler/0.1"}
}

const maxBody = 32 << 20

func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json, application/xml;q=0.9, */*;q=0.5")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return nil, fmt.Errorf("GET %s: %w", ue.URL, ue.Err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", rawURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: status %d", rawURL, resp.StatusCode)
	}
	return body, nil
}

func (c *Client) getJSON(ctx context.Context, rawURL string, v any) error {
	body, err := c.get(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GET %s: decode: %w", rawURL, err)
	}
	return nil
}

// Company is one entry of companies.yaml.
type Company struct {
	Name   string `yaml:"name"`
	ATS    string `yaml:"ats"`
	Slug   string `yaml:"slug"`
	Region string `yaml:"region,omitempty"`
}

func LoadCompanies(path string) ([]Company, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cs []Company
	if err := yaml.Unmarshal(data, &cs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, c := range cs {
		if c.Name == "" || c.Slug == "" {
			return nil, fmt.Errorf("%s: entry %d needs name and slug", path, i+1)
		}
	}
	return cs, nil
}

func ForCompany(c *Client, co Company) (Source, error) {
	switch strings.ToLower(co.ATS) {
	case "greenhouse":
		return &Greenhouse{C: c, Company: co.Name, Slug: co.Slug}, nil
	case "lever":
		s := &Lever{C: c, Company: co.Name, Slug: co.Slug}
		if strings.EqualFold(co.Region, "eu") {
			s.Base = "https://api.eu.lever.co"
		}
		return s, nil
	case "ashby":
		return &Ashby{C: c, Company: co.Name, Slug: co.Slug}, nil
	case "recruitee":
		return &Recruitee{C: c, Company: co.Name, Slug: co.Slug}, nil
	case "personio":
		return &Personio{C: c, Company: co.Name, Slug: co.Slug}, nil
	}
	return nil, fmt.Errorf("company %s: unknown ats %q", co.Name, co.ATS)
}

// All builds every board source plus one source per company.
func All(c *Client, companies []Company, p *profile.Profile) ([]Source, error) {
	srcs := []Source{
		&Remotive{C: c},
		&RemoteOK{C: c},
		&Jobicy{C: c},
		&Himalayas{C: c, Country: p.Country, Queries: p.HimalayasQueries, MaxAge: time.Duration(p.MaxAgeDays) * 24 * time.Hour},
		&HackerNews{C: c},
	}
	for _, co := range companies {
		s, err := ForCompany(c, co)
		if err != nil {
			return nil, err
		}
		srcs = append(srcs, s)
	}
	return srcs, nil
}

// flexFloat accepts numbers that boards send either as JSON numbers or as
// strings.
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = flexFloat(v)
	return nil
}

func hourlyRange(from, to float64, currency, period string) (lo, hi float64, text string) {
	lo, _ = job.HourlyUSD(from, currency, period)
	hi, _ = job.HourlyUSD(to, currency, period)
	cur := strings.ToUpper(currency)
	switch {
	case from > 0 && from == to:
		text = fmt.Sprintf("%s %s %s", cur, amount(from), periodWord(period))
	case from > 0 && to > 0:
		text = fmt.Sprintf("%s %s–%s %s", cur, amount(from), amount(to), periodWord(period))
	case to > 0:
		text = fmt.Sprintf("up to %s %s %s", cur, amount(to), periodWord(period))
	case from > 0:
		text = fmt.Sprintf("from %s %s %s", cur, amount(from), periodWord(period))
	}
	return lo, hi, strings.TrimSpace(text)
}

func amount(v float64) string {
	if v >= 1000 {
		return strconv.FormatFloat(v/1000, 'f', -1, 64) + "k"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func periodWord(period string) string {
	p := strings.ToLower(period)
	switch {
	case strings.Contains(p, "hour"):
		return "per hour"
	case strings.Contains(p, "day"):
		return "per day"
	case strings.Contains(p, "week"):
		return "per week"
	case strings.Contains(p, "month"):
		return "per month"
	case strings.Contains(p, "year"), strings.Contains(p, "annual"):
		return "per year"
	}
	return ""
}

func parseTime(layouts []string, s string) time.Time {
	for _, l := range layouts {
		if t, err := time.Parse(l, strings.TrimSpace(s)); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
