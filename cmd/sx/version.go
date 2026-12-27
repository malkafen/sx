package main

import "runtime/debug"

func installedVersion() string {
	info, _ := debug.ReadBuildInfo()
	return buildVersion(version, info)
}

func buildVersion(link string, info *debug.BuildInfo) string {
	if link != "" {
		return link
	}
	if info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
