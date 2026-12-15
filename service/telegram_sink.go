package service

// The Telegram channel behind the notification bus (service/core's
// TelegramSink) and the Bot API clients the service builds.

import (
	"github.com/Protomothis/smartthings-pc-control/service/core"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
)

// telegramBaseURL is where every telegram.Client built by the service
// points. Tests swap it for an httptest.Server; production leaves the
// public endpoint.
var telegramBaseURL = telegram.DefaultBaseURL

// newTelegramClient builds a Bot API client for a plaintext token. Callers
// must secret.Unprotect the stored config value first (see liveBotToken).
func newTelegramClient(token string) *telegram.Client {
	return core.NewTelegramClient(token, telegramBaseURL, logMsg)
}

// liveBotToken returns the decrypted bot token from a TelegramConfig
// (core.LiveBotToken).
func liveBotToken(tg TelegramConfig) (string, error) { return core.LiveBotToken(tg) }

// telegramPCName is the footer name: telegram.pc_name or the hostname.
func telegramPCName(tg TelegramConfig) string { return core.TelegramPCName(tg) }

// liveSink is the notify.Sink installed by startNotifier (core.TelegramSink):
// it re-reads getConfig().Telegram on every Send.
type liveSink = core.TelegramSink

// newLiveSink returns the config-following Telegram sink.
func newLiveSink() *liveSink {
	return &core.TelegramSink{
		Config:  getConfig,
		BaseURL: func() string { return telegramBaseURL },
		Log:     logMsg,
	}
}

// startLiveNotifier installs the Telegram sink behind the notification bus
// with the grace-message hook attached (tgCtl.RememberGraceMessage).
// windows.go calls it at service start; tests wire the pieces themselves.
func startLiveNotifier() {
	s := newLiveSink()
	s.SetOnSent(tgCtl.RememberGraceMessage)
	startNotifier(s)
}
