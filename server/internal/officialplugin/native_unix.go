//go:build darwin || (linux && cgo)

package officialplugin

import "github.com/ebitengine/purego"

func loadDecoder(path string, open any) error {
	handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return err
	}
	symbol, err := purego.Dlsym(handle, "croon_unpack_v1")
	if err != nil {
		_ = purego.Dlclose(handle)
		return err
	}
	purego.RegisterFunc(open, symbol)
	return nil
}
