//go:build !(darwin && !ios) && !(linux && !android && (amd64 || arm64)) && !(windows && (amd64 || arm64)) && !js

package desktop

func enableNotificationSenders() {}
func linkNotificationImages()    {}
func linkThumbBars()             {}
