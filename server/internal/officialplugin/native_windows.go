package officialplugin

import (
	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

func loadDecoder(path string, open any) error {
	handle, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	if err != nil {
		return err
	}
	symbol, err := windows.GetProcAddress(handle, "croon_unpack_v1")
	if err != nil {
		_ = windows.FreeLibrary(handle)
		return err
	}
	purego.RegisterFunc(open, symbol)
	return nil
}
