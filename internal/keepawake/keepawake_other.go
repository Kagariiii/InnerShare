//go:build !darwin && !windows

package keepawake

import "com.innershare.app/internal/logx"

type noopPlatform struct{}

func newPlatform(*logx.Logger) platform { return noopPlatform{} }

func (noopPlatform) Start() error { return nil }
func (noopPlatform) Stop() error  { return nil }
func (noopPlatform) Close() error { return nil }
