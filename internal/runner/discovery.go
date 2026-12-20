package runner

import (
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// runtimeState 对应 T3 serverRuntimeState.ts 的版本 1 格式，不读取任何凭据。
type runtimeState struct {
	Version       int    `json:"version"`
	PID           int    `json:"pid"`
	Port          int    `json:"port"`
	Origin        string `json:"origin"`
	StartedAt     string `json:"startedAt"`
	ServerVersion string `json:"serverVersion"`
}

// discover 优先使用明确配置，否则读取 T3 HOME 中实际运行状态文件。
func discover(opts T3Options) (runtimeState, error) {
	if opts.Origin != "" || opts.Port != 0 {
		origin := opts.Origin
		if origin == "" {
			origin = "http://127.0.0.1:" + strconv.Itoa(opts.Port)
		}
		canonical, port, err := loopbackOrigin(origin)
		if err != nil || (opts.Port != 0 && port != opts.Port) {
			return runtimeState{}, errors.New("T3 覆盖地址必须是匹配端口的 HTTP loopback origin")
		}
		// 显式覆盖可能没有对应 runtime file；仅验证协议，不宣称 PID 已校验。
		return runtimeState{Origin: canonical, Port: port}, nil
	}
	if opts.RuntimePath != "" {
		return readRuntime(opts.RuntimePath)
	}
	home := opts.HomeDir
	if home == "" {
		home = os.Getenv("T3CODE_HOME")
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return runtimeState{}, errors.New("无法定位 T3 HOME")
		}
		home = filepath.Join(userHome, ".t3")
	}
	// 正常运行使用 userdata；开发模式使用 dev。仅当首选不存在时考虑开发状态。
	state, err := readRuntime(filepath.Join(home, "userdata", "server-runtime.json"))
	if errors.Is(err, os.ErrNotExist) {
		state, err = readRuntime(filepath.Join(home, "dev", "server-runtime.json"))
		if errors.Is(err, os.ErrNotExist) {
			return state, errors.Join(ErrUnavailable, err)
		}
	}
	return state, err
}

// readRuntime 验证状态版本、端口、时间和 PID 存活，不泄露文件原始内容。
func readRuntime(path string) (runtimeState, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return runtimeState{}, os.ErrNotExist
	}
	if err != nil {
		return runtimeState{}, errors.New("无法读取 T3 runtime 文件")
	}
	defer f.Close()
	const maxRuntimeBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxRuntimeBytes+1))
	var state runtimeState
	if err != nil || len(data) > maxRuntimeBytes || json.Unmarshal(data, &state) != nil || state.Version != 1 {
		return runtimeState{}, errors.New("T3 runtime 文件格式无效")
	}
	origin, port, err := loopbackOrigin(state.Origin)
	if err != nil || port != state.Port {
		return runtimeState{}, errors.New("T3 runtime 地址非 loopback 或端口不一致")
	}
	if _, err := time.Parse(time.RFC3339Nano, state.StartedAt); err != nil {
		return runtimeState{}, errors.New("T3 runtime 启动时间无效")
	}
	if !processAlive(state.PID) {
		return runtimeState{}, errors.Join(ErrUnavailable, errors.New("T3 runtime PID 不存活或无法验证"))
	}
	state.Origin = origin
	return state, nil
}

// loopbackOrigin 仅接受无认证、路径、查询的 HTTP 本地地址；localhost 固定映射 IPv4，防止 DNS 重绑定。
func loopbackOrigin(raw string) (string, int, error) {
	u, err := url.Parse(raw)
	invalid := errors.New("无效的 loopback origin")
	if err != nil || u.Scheme != "http" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return "", 0, invalid
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.IsLoopback() || addr.Zone() != "" {
		return "", 0, invalid
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return "", 0, invalid
	}
	return "http://" + netip.AddrPortFrom(addr, uint16(port)).String(), port, nil
}
