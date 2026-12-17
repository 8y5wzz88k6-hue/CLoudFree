package queue

import (
	"os"

	"pandl/internal/config"
	"pandl/internal/engine"
	"pandl/internal/share"
)

func driveEngine(provider string, s config.Settings) string {
	mode := map[string]string{share.Quark: s.Engines.Quark, share.Baidu: s.Engines.Baidu, share.Pan123: s.Engines.Pan123, share.Mega: s.Engines.Mega, share.PikPak: s.Engines.PikPak}[provider]
	if mode != "" {
		return mode
	}
	if s.NativeOnly {
		return "native"
	}
	if s.NDM {
		return "ndm"
	}
	if s.Segmented {
		return "segments"
	}
	return "dual"
}

// Keep the original Baidu preference independent of the other drives.
func stableDrive(provider string) bool {
	switch provider {
	case share.Baidu:
		return config.BaiduStable()
	case share.Quark, share.Pan123, share.Mega, share.PikPak:
		return os.Getenv("CLOUDFREE_PAN_MODE") == "stable"
	}
	return false
}

// Keep provider restrictions, including the Baidu web range size. Only the
// local stable-mode cap is replaced by the direct multi-range policy.
func segmentSource(provider string, src *engine.Source) *engine.Source {
	// MEGA constructs an independent CTR stream at the exact byte offset
	// for each range. Keep MAC verification and exclude other decryptors.
	if src == nil || src.URL == "" || src.Open != nil || src.Fetch != nil ||
		(src.Decrypt != nil && (provider != share.Mega || src.Verify == nil || src.VerifyName != "Mega MAC")) || src.NoRange ||
		src.Size < 2<<20 || src.MaxConns == 1 {
		return stableSource(provider, src)
	}
	s := *src
	if provider == share.Baidu && s.ComparePair && s.AriaLimit > 0 {
		s.MaxConns = s.AriaLimit
	}
	s.ComparePair = false
	s.ReconnectSlow = false
	s.Segmented = true
	s.AriaLimit = 0
	return &s
}

// Apply the policy to a local copy on both initial resolution and URL refresh.
// Baidu already handles its own per-account and file size rules.
func stableSource(provider string, src *engine.Source) *engine.Source {
	if provider == share.Baidu || src == nil || src.Open != nil || src.Fetch != nil || src.URL == "" {
		return src
	}
	s := *src
	if s.Decrypt == nil && !s.NoRange && s.Size >= 64<<20 {
		s.AriaLimit = s.MaxConns
		if s.AriaLimit == 0 {
			s.AriaLimit = 8
		}
	}
	if s.MaxConns == 0 || s.MaxConns > 2 {
		s.MaxConns = 2
	}
	// Don't break a healthy Quark transfer just because throughput fluctuated.
	// The normal stall timeout and error recovery remain active.
	s.ReconnectSlow = false
	s.ComparePair = !s.NoRange && s.MaxConns == 2 && s.Size >= 64<<20
	return &s
}
