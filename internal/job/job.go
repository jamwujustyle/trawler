package job

import (
	"context"
	"html"
	"regexp"
	"strings"
	"time"
)

type Remote int

const (
	RemoteUnknown Remote = iota
	RemoteYes
	RemoteNo
)

type Employment string

const (
	EmploymentUnknown Employment = ""
	FullTime          Employment = "full-time"
	PartTime          Employment = "part-time"
	Contract          Employment = "contract"
	Freelance         Employment = "freelance"
	Internship        Employment = "internship"
)

// Job is one posting as a source reports it. Fields a source does not know
// stay at their zero value.
type Job struct {
	Source     string
	Via        string
	ID         string
	Company    string
	Title      string
	Location   string
	Remote     Remote
	Employment Employment
	URL        string
	PostedAt   time.Time

	Description string
	// Detail loads Description when the listing does not include it.
	Detail func(ctx context.Context) (string, error)

	// MultiRole marks postings that may list several roles, such as a
	// Hacker News comment; the role check then also reads the description.
	MultiRole bool

	// TimezoneOffsets lists the UTC offsets a posting accepts; empty means
	// no restriction.
	TimezoneOffsets []float64

	PayMinHourly float64
	PayMaxHourly float64
	PayText      string
}

func (j Job) Key() string { return j.Source + ":" + j.ID }

var (
	nonAlnum = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	// Boards repost one role with the workplace or engagement in the title,
	// such as "Engineer | Global, Remote - Contract"; those words are dropped
	// so the reposts share a fingerprint.
	titleNoise = regexp.MustCompile(`\b(?:remote|global|globally|worldwide|anywhere|international|contract|contractor|freelance|freelancer|hybrid|onsite|on site|full time|fulltime|part time|parttime|flex time)\b`)
	titleAbbr  = strings.NewReplacer(" sr ", " senior ", " jr ", " junior ")
)

func Fingerprint(company, title string) string {
	norm := func(s string) string {
		return strings.TrimSpace(nonAlnum.ReplaceAllString(strings.ToLower(s), " "))
	}
	t := titleAbbr.Replace(" " + norm(title) + " ")
	t = strings.Join(strings.Fields(titleNoise.ReplaceAllString(t, " ")), " ")
	return norm(company) + "|" + t
}

func (j Job) Fingerprint() string { return Fingerprint(j.Company, j.Title) }

// Employment codes such as fulltime_permanent use underscores, so these
// patterns treat anything but a letter as a word edge.
func letters(p string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:^|[^a-z])(?:` + p + `)(?:$|[^a-z])`)
}

var (
	reIntern    = letters(`intern|internship|trainee|apprentice|apprenticeship`)
	reFreelance = letters(`freelance|freelancer|freelancing`)
	reContract  = letters(`contract|contractor|temporary|temp|fixed[- _]?term`)
	rePartTime  = letters(`part[- _]?time`)
	reFullTime  = letters(`full[- _]?time|permanent`)
)

func ParseEmployment(s string) Employment {
	switch {
	case s == "":
		return EmploymentUnknown
	case reIntern.MatchString(s):
		return Internship
	case reFreelance.MatchString(s):
		return Freelance
	case reContract.MatchString(s):
		return Contract
	case rePartTime.MatchString(s):
		return PartTime
	case reFullTime.MatchString(s):
		return FullTime
	}
	return EmploymentUnknown
}

// Rough conversion rates, used only to compare stated pay with the floor.
var usdPer = map[string]float64{"USD": 1, "EUR": 1.15, "GBP": 1.33}

// HourlyUSD converts an amount paid per period to US dollars per hour,
// assuming full-time hours. It reports false for unknown currencies or
// periods.
func HourlyUSD(amount float64, currency, period string) (float64, bool) {
	rate, ok := usdPer[strings.ToUpper(strings.TrimSpace(currency))]
	if !ok || amount <= 0 {
		return 0, false
	}
	p := strings.ToLower(period)
	var hours float64
	switch {
	case strings.Contains(p, "hour"):
		hours = 1
	case strings.Contains(p, "day") || strings.Contains(p, "daily"):
		hours = 8
	case strings.Contains(p, "week"):
		hours = 40
	case strings.Contains(p, "month"):
		hours = 2080.0 / 12
	case strings.Contains(p, "year") || strings.Contains(p, "annual"):
		hours = 2080
	default:
		return 0, false
	}
	return amount * rate / hours, true
}

var (
	reBlock = regexp.MustCompile(`(?i)<\s*(?:br|/p|/li|/div|/h[1-6]|/tr|/ul|/ol)\s*/?>`)
	reTag   = regexp.MustCompile(`<[^>]*>`)
	reSpace = regexp.MustCompile(`[ \t\r\f\v\x{00a0}]+`)
	reLines = regexp.MustCompile(`\n\s*\n+`)
)

// Text turns posting HTML into plain text. It unescapes before stripping
// tags because some boards send HTML that is itself entity-escaped.
func Text(s string) string {
	s = html.UnescapeString(s)
	s = reBlock.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = reSpace.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	s = strings.Join(lines, "\n")
	return strings.TrimSpace(reLines.ReplaceAllString(s, "\n\n"))
}

func Truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
