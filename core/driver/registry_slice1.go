package driver

// slice1InitFuncs 由各网盘适配子包或汇总入口调用，保持单向无环依赖。
var slice1Registered bool

// IsSlice1Initialized 返回适配注册状态标记。
func IsSlice1Initialized() bool {
	return slice1Registered
}

// MarkSlice1Initialized 标记切片 1 驱动适配已完成注册。
func MarkSlice1Initialized() {
	slice1Registered = true
}
