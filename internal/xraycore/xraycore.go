// Package xraycore встраивает Xray-core как Go-модуль: полноценный Xray
// запускается в процессе Krilvox, без внешнего xray.exe.
package xraycore

import (
	"github.com/xtls/xray-core/core"
)

// Instance — запущенный экземпляр Xray-core.
type Instance struct {
	inner *core.Instance
}

// Start запускает Xray-core с JSON-конфигом.
func Start(configJSON []byte) (*Instance, error) {
	inst, err := core.StartInstance("json", configJSON)
	if err != nil {
		return nil, err
	}
	return &Instance{inner: inst}, nil
}

// Close останавливает экземпляр и освобождает TUN-интерфейс.
func (i *Instance) Close() error {
	if i == nil || i.inner == nil {
		return nil
	}
	return i.inner.Close()
}

// Version возвращает версию встроенного Xray-core.
func Version() string {
	return core.Version()
}
