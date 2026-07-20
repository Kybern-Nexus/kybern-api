package architecture

import (
	"io/fs"
	"os"
)

func osDirFSImpl(path string) fs.FS {
	return os.DirFS(path)
}
