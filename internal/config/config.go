// Package config loads and validates rss2torznab's configuration.
//
// One YAML file holds everything. Scalar keys can be overridden by environment variables named
// RSS2TORZNAB_ plus the key path in upper case with "__" between levels (site.min_gap is
// RSS2TORZNAB_SITE__MIN_GAP). List keys cannot be overridden. Site-specific lists (country tags,
// daily categories, site types) have no defaults: they belong in the deployment's file. Secret keys also accept <VAR>_FILE,
// a path whose trimmed contents are the value.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// CatalogueCollectorName is the collector name of the Sonarr catalogue refresh in telemetry. A feed
// is a collector under its own name, so no feed may take this one while Sonarr is configured.
const CatalogueCollectorName = "sonarr_catalogue"

// EnvPrefix starts every environment override.
const EnvPrefix = "RSS2TORZNAB_"

// Floors and ceilings enforced at start-up.
const (
	MinFeedInterval  = 30 * time.Minute
	MinGap           = 2 * time.Second
	MaxDownloadWait  = 70 * time.Second
	MaxFetchTimeout  = 20 * time.Second
	MinSonarrRefresh = time.Hour
	MinAPIKeyLength  = 32
)

// Duration is a time.Duration written as "10s", "2h" in YAML and env.
type Duration time.Duration

// UnmarshalYAML parses a duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*d = Duration(v)
	return nil
}

// D returns the value as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// Category is a site category as named in the feed.
type Category struct {
	ID   int    `yaml:"id"`
	Name string `yaml:"name"`
}

// SiteType maps one site type label to a Torznab category.
type SiteType struct {
	Name     string `yaml:"name"`
	Category int    `yaml:"category"`
	Pack     bool   `yaml:"pack"` // the type holds season packs
}

// Site holds everything about the tracker site.
type Site struct {
	Adapter           string     `yaml:"adapter"`
	BaseURL           string     `yaml:"base_url"`
	RSSKey            string     `yaml:"rss_key" secret:"true"`
	UserAgent         string     `yaml:"user_agent"`
	MinGap            Duration   `yaml:"min_gap"`
	ReleaseGroup      string     `yaml:"release_group"`
	TitleStrip        []string   `yaml:"title_strip"`
	CountryTags       []string   `yaml:"country_tags"`
	FlagLabels        string     `yaml:"flag_labels"`
	PartAsEpisode     bool       `yaml:"part_as_episode"`
	DailyCategories   []string   `yaml:"daily_categories"`
	Categories        []Category `yaml:"categories"`
	Types             []SiteType `yaml:"types"`
	ExcludeCategories []int      `yaml:"exclude_categories"`
}

// Feed is one feed to poll.
type Feed struct {
	Name     string   `yaml:"name"`
	ID       int      `yaml:"id"`
	Interval Duration `yaml:"interval"`
	Jitter   Duration `yaml:"jitter"`

	jitterSet bool // jitter was written in the file, so an explicit 0s is kept
}

// Torznab holds result defaults.
type Torznab struct {
	Seeders *int `yaml:"seeders"`
	Peers   *int `yaml:"peers"`
}

// Download holds download-proxy limits.
type Download struct {
	WaitMax      Duration `yaml:"wait_max"`
	FetchTimeout Duration `yaml:"fetch_timeout"`
}

// Sonarr holds the optional catalogue source.
type Sonarr struct {
	URL     string   `yaml:"url"`
	APIKey  string   `yaml:"api_key" secret:"true"`
	Refresh Duration `yaml:"refresh"`
	// UmbrellaSeries are TVDB ids of series whose episodes are separate programmes (a channel's
	// documentaries strand), matched to releases by air date and episode title.
	UmbrellaSeries []int64 `yaml:"umbrella_series"`
}

// QBittorrent holds the optional download client whose grabs are renamed to their served titles.
type QBittorrent struct {
	URL      string `yaml:"url"`
	Username string `yaml:"username"`
	Password string `yaml:"password" secret:"true"`
	Category string `yaml:"category"` // only torrents in it are renamed
	// KeepSeeding lifts the global inactive-seeding limit from grabbed torrents.
	KeepSeeding bool `yaml:"keep_seeding"`
}

// OTLP holds the optional metrics exporter.
type OTLP struct {
	Endpoint   string `yaml:"endpoint"`
	InstanceID string `yaml:"instance_id"`
	Token      string `yaml:"token" secret:"true"`
}

// Backup holds the daily snapshot settings.
type Backup struct {
	Keep int `yaml:"keep"`
}

// Config is the whole configuration.
type Config struct {
	Listen      string      `yaml:"listen"`
	PublicURL   string      `yaml:"public_url"`
	DataDir     string      `yaml:"data_dir"`
	APIKey      string      `yaml:"api_key" secret:"true"`
	LogLevel    string      `yaml:"log_level"`
	Site        Site        `yaml:"site"`
	Feeds       []Feed      `yaml:"feeds"`
	Torznab     Torznab     `yaml:"torznab"`
	Download    Download    `yaml:"download"`
	Sonarr      Sonarr      `yaml:"sonarr"`
	QBittorrent QBittorrent `yaml:"qbittorrent"`
	OTLP        OTLP        `yaml:"otlp"`
	Backup      Backup      `yaml:"backup"`
}

// Env reads one environment variable.
type Env func(key string) (string, bool)

// Load reads the file at path, applies defaults and environment overrides, and validates.
func Load(path string, env Env, version string) (*Config, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- the operator names the config file
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return Parse(raw, env, version)
}

// Parse is Load without the file read.
func Parse(raw []byte, env Env, version string) (*Config, error) {
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	var present struct {
		Feeds []map[string]any `yaml:"feeds"`
	}
	if err := yaml.Unmarshal(raw, &present); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	for i := range c.Feeds {
		if i < len(present.Feeds) {
			_, c.Feeds[i].jitterSet = present.Feeds[i]["jitter"]
		}
	}
	c.defaults(version)
	if err := applyEnv(reflect.ValueOf(&c).Elem(), "", env); err != nil {
		return nil, err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) defaults(version string) {
	setStr := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	setDur := func(p *Duration, v time.Duration) {
		if *p == 0 {
			*p = Duration(v)
		}
	}
	setStr(&c.Listen, ":8080")
	setStr(&c.DataDir, "/data")
	setStr(&c.LogLevel, "info")
	setStr(&c.Site.Adapter, "unit3d")
	setStr(&c.Site.UserAgent, "rss2torznab/"+version)
	setStr(&c.Site.FlagLabels, "unknown")
	setDur(&c.Site.MinGap, 10*time.Second)
	for i := range c.Feeds {
		setDur(&c.Feeds[i].Interval, 2*time.Hour)
		if !c.Feeds[i].jitterSet {
			c.Feeds[i].Jitter = Duration(10 * time.Minute)
		}
	}
	one := func(p **int) {
		if *p == nil {
			v := 1
			*p = &v
		}
	}
	one(&c.Torznab.Seeders)
	one(&c.Torznab.Peers)
	setDur(&c.Download.WaitMax, MaxDownloadWait)
	setDur(&c.Download.FetchTimeout, MaxFetchTimeout)
	setDur(&c.Sonarr.Refresh, 6*time.Hour)
	if c.Backup.Keep == 0 {
		c.Backup.Keep = 7
	}
}

// applyEnv walks scalar fields, applying RSS2TORZNAB_<PATH> and, for secrets, <VAR>_FILE.
func applyEnv(v reflect.Value, path string, env Env) error {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if tag == "" || tag == "-" {
			continue
		}
		key := tag
		if path != "" {
			key = path + "." + tag
		}
		fv := v.Field(i)
		if f.Type.Kind() == reflect.Struct {
			if err := applyEnv(fv, key, env); err != nil {
				return err
			}
			continue
		}
		name := EnvPrefix + strings.ToUpper(strings.ReplaceAll(key, ".", "__"))
		val, ok := env(name)
		if f.Tag.Get("secret") == "true" {
			if p, okf := env(name + "_FILE"); okf && p != "" {
				b, err := os.ReadFile(p) // #nosec G304 -- the operator names the secret file
				if err != nil {
					return fmt.Errorf("%s_FILE: read: %w", name, err)
				}
				val, ok = strings.TrimSpace(string(b)), true
			}
		}
		if !ok {
			continue
		}
		if err := setScalar(fv, val); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func setScalar(fv reflect.Value, s string) error {
	switch fv.Interface().(type) {
	case string:
		fv.SetString(s)
	case Duration:
		d, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		fv.Set(reflect.ValueOf(Duration(d)))
	case bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		fv.SetBool(b)
	case int:
		n, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		fv.SetInt(int64(n))
	case *int:
		n, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		fv.Set(reflect.ValueOf(&n))
	default:
		return errors.New("cannot be set from the environment")
	}
	return nil
}

var groupRE = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func (c *Config) validate() error {
	var errs []error
	bad := func(key, format string, a ...any) { errs = append(errs, fmt.Errorf(key+": "+format, a...)) }
	absURL := func(key, s string, https bool) {
		u, err := url.Parse(s)
		switch {
		case s == "":
			bad(key, "required")
		case err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https"):
			bad(key, "must be an absolute http(s) URL")
		case https && u.Scheme != "https":
			bad(key, "must use https")
		}
	}
	absURL("public_url", c.PublicURL, false)
	if len(c.APIKey) < MinAPIKeyLength {
		bad("api_key", "required, at least %d characters", MinAPIKeyLength)
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		bad("log_level", "must be debug, info, warn or error")
	}
	if c.Site.Adapter != "unit3d" {
		bad("site.adapter", "unknown adapter %q", c.Site.Adapter)
	}
	absURL("site.base_url", c.Site.BaseURL, true)
	if c.Site.RSSKey == "" {
		bad("site.rss_key", "required")
	}
	if c.Site.MinGap.D() < MinGap {
		bad("site.min_gap", "must be at least %s", MinGap)
	}
	if !groupRE.MatchString(c.Site.ReleaseGroup) {
		bad("site.release_group", "required, letters and digits only")
	}
	for i, p := range c.Site.TitleStrip {
		if _, err := regexp.Compile(p); err != nil {
			bad(fmt.Sprintf("site.title_strip[%d]", i), "bad regular expression")
		}
	}
	switch c.Site.FlagLabels {
	case "unknown", "trusted", "swapped":
	default:
		bad("site.flag_labels", "must be unknown, trusted or swapped")
	}
	if len(c.Site.Categories) == 0 {
		bad("site.categories", "required")
	}
	if len(c.Site.Types) == 0 {
		bad("site.types", "required, at least one entry")
	}
	typeSeen := map[string]bool{}
	for i, t := range c.Site.Types {
		k := fmt.Sprintf("site.types[%d]", i)
		if t.Name == "" || typeSeen[t.Name] {
			bad(k+".name", "required and unique (site.types)")
		}
		typeSeen[t.Name] = true
		switch t.Category {
		case 5030, 5040, 5045:
		default:
			bad(k+".category", "must be 5030, 5040 or 5045 (site.types)")
		}
	}
	if len(c.Feeds) == 0 {
		bad("feeds", "at least one feed is required")
	}
	seen := map[string]bool{}
	for i, f := range c.Feeds {
		k := fmt.Sprintf("feeds[%d]", i)
		if f.Name == "" || seen[f.Name] {
			bad(k+".name", "required and unique")
		}
		seen[f.Name] = true
		if f.Name == CatalogueCollectorName && c.Sonarr.URL != "" {
			bad(k+".name", "%q names the catalogue refresh in telemetry; choose another", CatalogueCollectorName)
		}
		if f.ID <= 0 {
			bad(k+".id", "required")
		}
		if f.Interval.D() < MinFeedInterval {
			bad(k+".interval", "must be at least %s", MinFeedInterval)
		}
		if f.Jitter.D() < 0 || f.Interval.D()-f.Jitter.D() < MinFeedInterval {
			bad(k+".jitter", "interval minus jitter must be at least %s", MinFeedInterval)
		}
	}
	if *c.Torznab.Seeders < 0 || *c.Torznab.Peers < 0 {
		bad("torznab", "seeders and peers must be 0 or more")
	}
	if c.Download.WaitMax.D() <= 0 || c.Download.WaitMax.D() > MaxDownloadWait {
		bad("download.wait_max", "must be above 0 and at most %s", MaxDownloadWait)
	}
	if c.Download.FetchTimeout.D() <= 0 || c.Download.FetchTimeout.D() > MaxFetchTimeout {
		bad("download.fetch_timeout", "must be above 0 and at most %s", MaxFetchTimeout)
	}
	if c.Sonarr.URL != "" {
		absURL("sonarr.url", c.Sonarr.URL, false)
		if c.Sonarr.APIKey == "" {
			bad("sonarr.api_key", "required when sonarr.url is set")
		}
		if c.Sonarr.Refresh.D() < MinSonarrRefresh {
			bad("sonarr.refresh", "must be at least %s", MinSonarrRefresh)
		}
	}
	if len(c.Sonarr.UmbrellaSeries) > 0 && c.Sonarr.URL == "" {
		bad("sonarr.umbrella_series", "requires sonarr.url")
	}
	for i, id := range c.Sonarr.UmbrellaSeries {
		if id <= 0 {
			bad(fmt.Sprintf("sonarr.umbrella_series[%d]", i), "must be a positive TVDB id")
		}
	}
	if c.QBittorrent.URL != "" {
		absURL("qbittorrent.url", c.QBittorrent.URL, false)
		if c.QBittorrent.Category == "" {
			bad("qbittorrent.category", "required when qbittorrent.url is set")
		}
	}
	if (c.QBittorrent.Username == "") != (c.QBittorrent.Password == "") {
		bad("qbittorrent", "username and password must be set together")
	}
	if c.OTLP.Endpoint != "" {
		absURL("otlp.endpoint", c.OTLP.Endpoint, false)
	}
	if (c.OTLP.InstanceID == "") != (c.OTLP.Token == "") {
		bad("otlp", "instance_id and token must be set together")
	}
	if c.Backup.Keep < 1 {
		bad("backup.keep", "must be 1 or more")
	}
	return errors.Join(errs...)
}

// Secrets returns every non-empty secret value, for log redaction.
func (c *Config) Secrets() []string {
	var out []string
	for _, s := range []string{c.APIKey, c.Site.RSSKey, c.Sonarr.APIKey, c.QBittorrent.Password, c.OTLP.Token} {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
