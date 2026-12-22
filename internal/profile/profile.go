package profile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Profile holds what a person is looking for. It is private: in CI it comes
// from the TRAWLER_PROFILE secret, locally from profile.yaml.
type Profile struct {
	Country   string  `yaml:"country"`
	UTCOffset float64 `yaml:"utc_offset"`

	HomeTerms      Terms `yaml:"home_terms"`
	WorldwideTerms Terms `yaml:"worldwide_terms"`
	RegionTerms    Terms `yaml:"region_terms"`

	Keywords      Terms `yaml:"keywords"`
	RoleTitles    Terms `yaml:"role_titles"`
	ExcludeTitles Terms `yaml:"exclude_titles"`

	IncludeFullTime bool    `yaml:"include_full_time"`
	MinHourlyUSD    float64 `yaml:"min_hourly_usd"`
	MaxAgeDays      int     `yaml:"max_age_days"`
	MinScore        int     `yaml:"min_score"`
	MaxPerRun       int     `yaml:"max_messages_per_run"`

	HimalayasQueries []string `yaml:"himalayas_queries"`

	Hash string `yaml:"-"`
}

func Parse(data []byte) (*Profile, error) {
	var p Profile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	sum := sha256.Sum256(data)
	p.Hash = hex.EncodeToString(sum[:6])
	return &p, nil
}

// Load reads the profile from the TRAWLER_PROFILE environment variable when
// set, otherwise from the first of paths that exists.
func Load(paths ...string) (*Profile, string, error) {
	if v := os.Getenv("TRAWLER_PROFILE"); strings.TrimSpace(v) != "" {
		p, err := Parse([]byte(v))
		return p, "TRAWLER_PROFILE", err
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, path, err
		}
		p, err := Parse(data)
		return p, path, err
	}
	return nil, "", fmt.Errorf("no profile: set TRAWLER_PROFILE or create one of %s", strings.Join(paths, ", "))
}

func (p *Profile) validate() error {
	switch {
	case len(p.Keywords) == 0:
		return errors.New("keywords is empty")
	case len(p.RoleTitles) == 0:
		return errors.New("role_titles is empty")
	case p.MaxAgeDays <= 0:
		return errors.New("max_age_days must be positive")
	case p.MaxPerRun <= 0:
		return errors.New("max_messages_per_run must be positive")
	case p.UTCOffset < -12 || p.UTCOffset > 14:
		return errors.New("utc_offset must be between -12 and 14")
	}
	return nil
}

// Term is a word or phrase matched case-insensitively at word edges, or a
// regular expression written as {name: ..., pattern: ...}.
type Term struct {
	Name string
	re   *regexp.Regexp
}

func NewTerm(word string) (Term, error) {
	word = strings.TrimSpace(word)
	if word == "" {
		return Term{}, errors.New("empty term")
	}
	re, err := regexp.Compile(`(?i)(?:^|[^\p{L}\p{N}])` + regexp.QuoteMeta(word) + `(?:$|[^\p{L}\p{N}])`)
	return Term{Name: word, re: re}, err
}

func (t *Term) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		term, err := NewTerm(n.Value)
		if err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		*t = term
		return nil
	}
	var raw struct {
		Name    string `yaml:"name"`
		Pattern string `yaml:"pattern"`
	}
	if err := n.Decode(&raw); err != nil {
		return err
	}
	if raw.Name == "" || raw.Pattern == "" {
		return fmt.Errorf("line %d: a pattern term needs name and pattern", n.Line)
	}
	re, err := regexp.Compile(raw.Pattern)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*t = Term{Name: raw.Name, re: re}
	return nil
}

func (t Term) MatchString(s string) bool { return t.re != nil && t.re.MatchString(s) }

type Terms []Term

func MustTerms(words ...string) Terms {
	ts := make(Terms, 0, len(words))
	for _, w := range words {
		t, err := NewTerm(w)
		if err != nil {
			panic(err)
		}
		ts = append(ts, t)
	}
	return ts
}

// Match returns the names of the terms found in s, without repeats.
func (ts Terms) Match(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range ts {
		if !seen[t.Name] && t.MatchString(s) {
			seen[t.Name] = true
			out = append(out, t.Name)
		}
	}
	return out
}

func (ts Terms) First(s string) (string, bool) {
	for _, t := range ts {
		if t.MatchString(s) {
			return t.Name, true
		}
	}
	return "", false
}
