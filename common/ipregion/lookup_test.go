package ipregion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFormatRegionDropsEmptyAndDuplicateParts(t *testing.T) {
	assert.Equal(t, "中国 广东省 深圳市 电信", formatRegion("中国|0|广东省|深圳市|电信"))
	assert.Equal(t, "内网IP", formatRegion("0|0|0|内网IP|内网IP"))
	assert.Equal(t, "", formatRegion("0|0|0|0|0"))
}

func TestLocationResolvesPublicIPv4Offline(t *testing.T) {
	assert.Contains(t, Location("8.8.8.8"), "United States")
	assert.Contains(t, Location("114.114.114.114"), "中国")
	assert.Equal(t, "Reserved", Location("127.0.0.1"))

	assert.Empty(t, Location(""))
	assert.Empty(t, Location("not-an-ip"))
	assert.Empty(t, Location("2001:4860:4860::8888"))
}
