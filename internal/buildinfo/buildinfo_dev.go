//go:build !production

// Package buildinfo 区分开发构建和正式打包构建。
//
// Wails 的正式构建通过 `-tags production` 编译，`wails3 dev` 和 `go test`
// 不带该标签。设置页据此在开发模式下提示用户不要开启开机自启。
package buildinfo

// Development 报告当前是否为开发构建。
func Development() bool { return true }
