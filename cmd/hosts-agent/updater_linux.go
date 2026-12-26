//go:build linux

package main

import "log"

func notifyUpdateAvailable(latest, downloadURL, notes string) {
	if notes != "" {
		log.Printf("[hosts-agent] 检测到新版本 v%s（当前 v%s）：%s | 下载地址: %s", latest, agentVersion, notes, downloadURL)
	} else {
		log.Printf("[hosts-agent] 检测到新版本 v%s（当前 v%s） | 下载地址: %s", latest, agentVersion, downloadURL)
	}
}
