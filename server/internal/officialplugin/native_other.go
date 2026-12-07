//go:build (!linux && !darwin && !windows) || (linux && !cgo)

package officialplugin

import "errors"

func loadDecoder(path string, open any) error {
	return errors.New("当前服务端构建不包含官方插件解包支持")
}
