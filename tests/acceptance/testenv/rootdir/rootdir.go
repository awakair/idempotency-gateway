package rootdir

import (
	"path/filepath"
	"runtime"
)

func Get() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..")
}
