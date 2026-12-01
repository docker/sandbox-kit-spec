package spec

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckKitPlatform(t *testing.T) {
	for _, p := range [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"linux", "s390x"}, {"darwin", "arm64"}} {
		require.NoError(t, CheckKitPlatform(p[0], p[1]), "%s/%s", p[0], p[1])
	}
	for _, p := range [][2]string{{"darwin", "amd64"}, {"windows", "amd64"}, {"linux", ""}, {"", ""}, {"Linux", "amd64"}} {
		require.EqualError(t, CheckKitPlatform(p[0], p[1]),
			`kit image declares platform "`+p[0]+"/"+p[1]+`"; a kit is linux/<arch> or darwin/arm64`)
	}
}
