package torznab

import (
	"net/http"
	"strconv"

	"github.com/rknightion/rss2torznab/internal/search"
)

func writeError(w http.ResponseWriter, code int, desc string) {
	// Sonarr reads the error code only from an HTTP 200 response.
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml0 + `<error code="` + strconv.Itoa(code) + `" description="` + esc(desc) + `"/>` + "\n"))
}

// writeCaps answers t=caps. Only TV is advertised, with no custom categories: Prowlarr maps custom
// categories to standard ones by name, and a name like "Movies" would sync the indexer to Radarr.
func writeCaps(w http.ResponseWriter, withTVDB bool) {
	tv := "q,season,ep"
	if withTVDB {
		tv += ",tvdbid"
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(xml0 + `<caps>
  <server version="1.0" title="rss2torznab"/>
  <limits max="` + strconv.Itoa(search.MaxLimit) + `" default="` + strconv.Itoa(search.MaxLimit) + `"/>
  <searching>
    <search available="yes" supportedParams="q"/>
    <tv-search available="yes" supportedParams="` + tv + `"/>
  </searching>
  <categories>
    <category id="5000" name="TV">
      <subcat id="5030" name="TV/SD"/>
      <subcat id="5040" name="TV/HD"/>
      <subcat id="5045" name="TV/UHD"/>
    </category>
  </categories>
</caps>
`))
}
