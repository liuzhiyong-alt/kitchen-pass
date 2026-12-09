package autostart

const entryName = "Kitchen Pass"

// startupValues 是单个注册表路径下的值操作，不暴露其他系统设置。
type startupValues interface {
	read(name string) (string, error)
	write(name, value string) error
	remove(name string) error
}

// runEntry 管理 Windows Run 中本应用的独立命名值。
type runEntry struct{ values startupValues }

// enabled 检查指定值是否存在且非空。
func (e runEntry) enabled() (bool, error) {
	value, err := e.values.read(entryName)
	return value != "", err
}

// install 总是引用当前 exe，双引号防止带空格的路径被拆为命令参数。
func (e runEntry) install(exe string) error { return e.values.write(entryName, `"`+exe+`"`) }

// remove 只移除应用自己的启动项。
func (e runEntry) remove() error { return e.values.remove(entryName) }
