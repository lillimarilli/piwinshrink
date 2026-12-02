//go:build windows

package tools

import _ "embed"

//go:embed bundle/tools_win64.tar.zst
var embeddedArchive []byte

const embeddedPlatformTag = "win64"
