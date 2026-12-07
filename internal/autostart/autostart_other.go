//go:build !darwin && !windows

package autostart

func platformIsEnabled() (bool, error) { return false, nil }

func platformEnable(string) error { return errUnsupported }

func platformDisable() error { return nil }

func platformRecordedExecutable() (string, error) { return "", errUnsupported }
