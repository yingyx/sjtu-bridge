package local

import (
	"encoding/hex"
	"runtime/debug"

	"github.com/yingyx/sjtu-bridge/contracts"
)

// Build reports a short source revision only when VCS metadata is present.
// Never include build arguments, executable paths or environment variables.
func Build() contracts.BridgeBuild {
	b := contracts.BridgeBuild{Revision: "unknown", StatusPaging: true}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				if len(setting.Value) >= 12 {
					if _, err := hex.DecodeString(setting.Value[:12]); err == nil {
						b.Revision = setting.Value[:12]
					}
				}
			case "vcs.modified":
				b.Modified = setting.Value == "true"
			}
		}
	}
	return b
}
