/** These names and URLs mirror the Manager's server-approved PyPI sources. */
export const PIP_INDEX_PRESETS = [
  { id: "official", label: "官方 PyPI", url: "https://pypi.org/simple" },
  { id: "tsinghua", label: "清华 TUNA", url: "https://mirrors.tuna.tsinghua.edu.cn/pypi/web/simple" },
  { id: "ustc", label: "中科大 USTC", url: "https://mirrors.ustc.edu.cn/pypi/simple" },
  { id: "bfsu", label: "北外 BFSU", url: "https://mirrors.bfsu.edu.cn/pypi/web/simple" },
  { id: "huawei", label: "华为云", url: "https://mirrors.huaweicloud.com/repository/pypi/simple" },
  { id: "aliyun", label: "阿里云", url: "https://mirrors.aliyun.com/pypi/simple/" },
] as const;

export type PipIndexPreset = typeof PIP_INDEX_PRESETS[number]["id"];
