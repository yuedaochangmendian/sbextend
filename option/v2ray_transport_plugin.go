package option

import (
	"fmt"
	"reflect"
	"sort"
	"sync"
)

// V2RayTransportPluginOptions 是每个外挂 transport options 类型必须实现的接口。
// 它把 option registry 和 transport registry 用同一个类型名绑定起来：注册时
// TransportType() 必须等于注册名，否则立即 panic，而不是等到第一次连接才暴露。
type V2RayTransportPluginOptions interface {
	TransportType() string
}

// V2RayTransportOptionFactory 分配一个零值的插件 options 实例（通常是
// *V2RayXHTTPOptions 之类的指针类型），由 V2RayTransportOptions.UnmarshalJSON
// 在遇到未知 type 时调用，拿到实例后 badjson.UnmarshallExcluded 填字段。
// 返回的值会存进 V2RayTransportOptions.Extra。
type V2RayTransportOptionFactory func() V2RayTransportPluginOptions

var (
	v2rayTransportOptionFactoryAccess sync.RWMutex
	v2rayTransportOptionFactoryMap    = map[string]V2RayTransportOptionFactory{}
)

// RegisterV2RayTransportOptions 注册一个 transport 类型名（如 "xhttp"）
// 到它的 options 工厂。插件包在 init() 里调用。
//
// 重复注册、工厂返回非指针、类型名与 TransportType() 不一致都会 panic：
// 这些都是 init() 阶段的编程错误，静默覆盖只会让后注册的插件遮蔽先注册的。
func RegisterV2RayTransportOptions(name string, factory V2RayTransportOptionFactory) {
	if name == "" {
		panic("option: empty v2ray transport plugin type")
	}
	if factory == nil {
		panic("option: nil v2ray transport options factory for " + name)
	}
	options := factory()
	if options == nil {
		panic("option: v2ray transport options factory for " + name + " returned nil")
	}
	value := reflect.ValueOf(options)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		panic("option: v2ray transport options factory for " + name + " must return a non-nil pointer, got " + value.Type().String())
	}
	transportType := options.TransportType()
	if transportType != name {
		panic(fmt.Sprintf("option: v2ray transport options %T reports type %q, registered as %q", options, transportType, name))
	}
	v2rayTransportOptionFactoryAccess.Lock()
	defer v2rayTransportOptionFactoryAccess.Unlock()
	if _, loaded := v2rayTransportOptionFactoryMap[name]; loaded {
		panic("option: duplicate v2ray transport options registration: " + name)
	}
	v2rayTransportOptionFactoryMap[name] = factory
}

// V2RayTransportPluginTypes lists the registered plugin transport types, sorted
// so callers (consistency checks, schema generation) are deterministic.
func V2RayTransportPluginTypes() []string {
	v2rayTransportOptionFactoryAccess.RLock()
	defer v2rayTransportOptionFactoryAccess.RUnlock()
	types := make([]string, 0, len(v2rayTransportOptionFactoryMap))
	for name := range v2rayTransportOptionFactoryMap {
		types = append(types, name)
	}
	sort.Strings(types)
	return types
}

// V2RayTransportPluginRegistered reports whether an options factory is
// registered for name. The transport registry uses it to reject a constructor
// registered without matching options.
func V2RayTransportPluginRegistered(name string) bool {
	v2rayTransportOptionFactoryAccess.RLock()
	defer v2rayTransportOptionFactoryAccess.RUnlock()
	_, loaded := v2rayTransportOptionFactoryMap[name]
	return loaded
}

// V2RayTransportPluginOptionsType returns the pointer type produced by the
// registered options factory, for schema generation and diagnostics.
func V2RayTransportPluginOptionsType(name string) (reflect.Type, bool) {
	factory, loaded := lookupV2RayTransportOptionFactory(name)
	if !loaded {
		return nil, false
	}
	options := factory()
	if options == nil {
		return nil, false
	}
	return reflect.TypeOf(options), true
}

func lookupV2RayTransportOptionFactory(name string) (V2RayTransportOptionFactory, bool) {
	v2rayTransportOptionFactoryAccess.RLock()
	defer v2rayTransportOptionFactoryAccess.RUnlock()
	factory, ok := v2rayTransportOptionFactoryMap[name]
	return factory, ok
}
