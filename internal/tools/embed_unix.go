//go:build !windows

package tools

import _ "embed"

//go:embed bundle/tools_unix.tar.zst
var embeddedArchive []byte

const embeddedPlatformTag = "unix"
