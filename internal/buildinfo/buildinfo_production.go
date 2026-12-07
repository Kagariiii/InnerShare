//go:build production

package buildinfo

// Development 报告当前是否为开发构建。正式打包构建固定返回 false。
func Development() bool { return false }
