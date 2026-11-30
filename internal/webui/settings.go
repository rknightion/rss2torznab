package webui

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/rknightion/rss2torznab/internal/config"
)

type setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type settingGroup struct {
	Name     string    `json:"name"`
	Settings []setting `json:"settings"`
}

// settingsView lists the running configuration. It is an allow-list: a key that is not named here is
// never shown, and a secret is only ever "set" or "not set".
func settingsView(c *config.Config) []settingGroup {
	secret := func(s string) string {
		if s == "" {
			return "not set"
		}
		return "set"
	}
	list := func(v []string) string {
		if len(v) == 0 {
			return "none"
		}
		return strings.Join(v, ", ")
	}
	var cats, types, excluded, umbrella []string
	for _, x := range c.Site.Categories {
		cats = append(cats, fmt.Sprintf("%s (%d)", x.Name, x.ID))
	}
	for _, x := range c.Site.Types {
		s := fmt.Sprintf("%s (%d)", x.Name, x.Category)
		if x.Pack {
			s = fmt.Sprintf("%s (%d, pack)", x.Name, x.Category)
		}
		types = append(types, s)
	}
	for _, x := range c.Site.ExcludeCategories {
		excluded = append(excluded, fmt.Sprint(x))
	}
	for _, x := range c.Sonarr.UmbrellaSeries {
		umbrella = append(umbrella, fmt.Sprint(x))
	}
	groups := []settingGroup{
		{"Server", []setting{
			{"listen", c.Listen}, {"public_url", safeURL(c.PublicURL)}, {"data_dir", c.DataDir}, {"log_level", c.LogLevel},
			{"api_key", secret(c.APIKey)}, {"backup.keep", fmt.Sprint(c.Backup.Keep)},
		}},
		{"Site", []setting{
			{"site.adapter", c.Site.Adapter}, {"site.base_url", safeURL(c.Site.BaseURL)}, {"site.rss_key", secret(c.Site.RSSKey)},
			{"site.user_agent", c.Site.UserAgent}, {"site.min_gap", c.Site.MinGap.D().String()}, {"site.release_group", c.Site.ReleaseGroup},
			{"site.title_strip", list(c.Site.TitleStrip)}, {"site.country_tags", list(c.Site.CountryTags)},
			{"site.daily_categories", list(c.Site.DailyCategories)}, {"site.part_as_episode", fmt.Sprint(c.Site.PartAsEpisode)},
			{"site.flag_labels", c.Site.FlagLabels}, {"site.categories", list(cats)}, {"site.exclude_categories", list(excluded)}, {"site.types", list(types)},
		}},
	}
	var feeds []setting
	for _, f := range c.Feeds {
		feeds = append(feeds, setting{f.Name, fmt.Sprintf("feed %d, every %s, jitter %s", f.ID, f.Interval.D(), f.Jitter.D())})
	}
	groups = append(groups, settingGroup{"Feeds", feeds},
		settingGroup{"Torznab and downloads", []setting{
			{"torznab.seeders", fmt.Sprint(*c.Torznab.Seeders)}, {"torznab.peers", fmt.Sprint(*c.Torznab.Peers)},
			{"download.wait_max", c.Download.WaitMax.D().String()}, {"download.fetch_timeout", c.Download.FetchTimeout.D().String()},
		}},
		settingGroup{"Sonarr", []setting{
			{"sonarr.url", safeURL(c.Sonarr.URL)}, {"sonarr.api_key", secret(c.Sonarr.APIKey)},
			{"sonarr.refresh", c.Sonarr.Refresh.D().String()}, {"sonarr.umbrella_series", list(umbrella)},
		}},
		settingGroup{"qBittorrent", []setting{
			{"qbittorrent.url", safeURL(c.QBittorrent.URL)}, {"qbittorrent.username", secret(c.QBittorrent.Username)},
			{"qbittorrent.password", secret(c.QBittorrent.Password)}, {"qbittorrent.category", c.QBittorrent.Category},
			{"qbittorrent.keep_seeding", fmt.Sprint(c.QBittorrent.KeepSeeding)},
		}},
		settingGroup{"Telemetry", []setting{
			{"otlp.endpoint", safeURL(c.OTLP.Endpoint)}, {"otlp.instance_id", secret(c.OTLP.InstanceID)}, {"otlp.token", secret(c.OTLP.Token)},
		}})
	return groups
}

// safeURL drops a URL's user, query and fragment, which can carry credentials.
func safeURL(s string) string {
	if s == "" {
		return "off"
	}
	u, err := url.Parse(s)
	if err != nil {
		return "set"
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}
