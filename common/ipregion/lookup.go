package ipregion

import (
	_ "embed"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

//go:embed ip2region_v4.xdb
var ipv4XDB []byte

var (
	searchOnce sync.Once
	searcher   *xdb.Searcher
	searchMu   sync.Mutex
)

// Location returns a display string for an IP address. IPv6 and unparsable
// values return an empty string. The database is offline and is not queried
// over the network.
func Location(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	db := ipv4Searcher()
	if db == nil {
		return ""
	}
	searchMu.Lock()
	raw, err := db.Search(ip)
	searchMu.Unlock()
	if err != nil {
		return ""
	}
	return formatRegion(raw)
}

func ipv4Searcher() *xdb.Searcher {
	searchOnce.Do(func() {
		loaded, err := xdb.NewWithBuffer(xdb.IPv4, ipv4XDB)
		if err != nil {
			common.SysError("failed to load ip2region database: " + err.Error())
			return
		}
		searcher = loaded
	})
	return searcher
}

func formatRegion(raw string) string {
	parts := strings.Split(raw, "|")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || part == "0" || slices.Contains(kept, part) {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, " ")
}
