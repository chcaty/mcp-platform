package contracts

import "strings"

// DefaultPipIndexURL is used when mcp.yaml does not declare PIP_INDEX_URL.
const DefaultPipIndexURL = "https://mirrors.tuna.tsinghua.edu.cn/pypi/web/simple"

var pipIndexPresets = map[string]string{
	"official": "https://pypi.org/simple",
	"tsinghua": DefaultPipIndexURL,
	"ustc":     "https://mirrors.ustc.edu.cn/pypi/simple",
	"bfsu":     "https://mirrors.bfsu.edu.cn/pypi/web/simple",
	"huawei":   "https://mirrors.huaweicloud.com/repository/pypi/simple",
	"aliyun":   "https://mirrors.aliyun.com/pypi/simple/",
}

// PipIndexPresetURL resolves a named, server-controlled PyPI endpoint.
func PipIndexPresetURL(name string) (string, bool) {
	url, ok := pipIndexPresets[strings.TrimSpace(name)]
	return url, ok
}
