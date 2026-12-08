package install

import "path/filepath"

const dataHomeEnv = "XDG_DATA_HOME"

func DefaultPrefix(getenv func(string) string, home string) string {
	if getenv != nil {
		if data := getenv(dataHomeEnv); data != "" {
			return filepath.Join(data, "snry-mwp")
		}
	}
	return filepath.Join(home, ".local", "share", "snry-mwp")
}
