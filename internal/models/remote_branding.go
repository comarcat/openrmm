package models

// The endpoint's chat and approval windows show the company logo in their
// header, in a RemoteLogoHeaderWidth x RemoteLogoHeaderHeight box at 100%
// display scaling. The server stores the logo at up to RemoteLogoStoreScale
// times that box, so it stays sharp on high-DPI screens, and at the box's own
// size when the larger PNG would not fit the 32 KiB budget.
const (
	RemoteLogoHeaderWidth  = 200
	RemoteLogoHeaderHeight = 48
	RemoteLogoStoreScale   = 2
)

// RemoteLogoMaxWidth and RemoteLogoMaxHeight bound a stored logo. Logos saved
// by earlier builds (at most 64x64, or 200x32) are within them.
const (
	RemoteLogoMaxWidth  = RemoteLogoHeaderWidth * RemoteLogoStoreScale
	RemoteLogoMaxHeight = RemoteLogoHeaderHeight * RemoteLogoStoreScale
)
