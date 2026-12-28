package download

import (
	"log/slog"

	"github.com/anacrolix/log"
	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"
)

type warnings struct{ logger *slog.Logger }

func (w warnings) Handle(r log.Record) {
	switch r.Level {
	case log.Warning:
		w.logger.Warn(r.Text())
	case log.Error, log.Critical:
		w.logger.Error(r.Text())
	}
}

func (m *Manager) config() *torrent.ClientConfig {
	c := torrent.NewDefaultClientConfig()
	c.DataDir = m.opt.Dir
	// Every torrent uses DeferStorageOpen and supplies its own disk.
	c.DefaultStorage = &disk{}
	c.ListenPort = 0
	c.DisableWebtorrent = true
	c.DisableWebseeds = true
	c.HTTPUserAgent = "BitTorrent/1.0"
	c.ExtendedHandshakeClientVersion = c.HTTPUserAgent
	c.UpnpID = "BitTorrent"
	c.Bep20 = ""
	c.EstablishedConnsPerTorrent = 40
	c.HalfOpenConnsPerTorrent = 10
	c.MaxUnverifiedBytes = 32 << 20
	c.Seed = true
	c.UploadRateLimiter = m.upload
	c.Logger = log.NewLogger().WithFilterLevel(log.Warning)
	c.Logger.SetHandlers(warnings{m.opt.Logger})
	if m.opt.loopback != nil {
		c.DisableTCP = true
		c.ListenPacket = m.opt.loopback
		c.ListenHost = func(string) string { return "127.0.0.1" }
		c.DisableIPv6 = true
		c.NoDHT = true
		c.DisableTrackers = true
		c.NoDefaultPortForwarding = true
		c.DisablePEX = true
	}
	return c
}

func uploadRate(n int64) rate.Limit {
	if n <= 0 {
		return rate.Inf
	}
	return rate.Limit(n)
}
