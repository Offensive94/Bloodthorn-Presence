// Package activity defines the subset of the Discord Rich Presence activity
// object that Bloodthorn Presence sends via RPC SET_ACTIVITY.
package activity

// Activity mirrors the fields accepted by RPC SET_ACTIVITY.
// See https://docs.discord.com/developers/topics/rpc#setactivity
type Activity struct {
	Type              *int        `json:"type,omitempty"`
	StatusDisplayType *int        `json:"status_display_type,omitempty"`
	Details           string      `json:"details,omitempty"`
	DetailsURL        string      `json:"details_url,omitempty"`
	State             string      `json:"state,omitempty"`
	StateURL          string      `json:"state_url,omitempty"`
	Timestamps        *Timestamps `json:"timestamps,omitempty"`
	Assets            *Assets     `json:"assets,omitempty"`
	Party             *Party      `json:"party,omitempty"`
	Buttons           []Button    `json:"buttons,omitempty"`
	Instance          bool        `json:"instance,omitempty"`
}

// Timestamps holds Unix timestamps in milliseconds.
type Timestamps struct {
	Start *int64 `json:"start,omitempty"`
	End   *int64 `json:"end,omitempty"`
}

// Assets describes the images and the texts/links attached to them.
type Assets struct {
	LargeImage string `json:"large_image,omitempty"`
	LargeText  string `json:"large_text,omitempty"`
	LargeURL   string `json:"large_url,omitempty"`
	SmallImage string `json:"small_image,omitempty"`
	SmallText  string `json:"small_text,omitempty"`
	SmallURL   string `json:"small_url,omitempty"`
}

// Party shows the current and maximum party size.
type Party struct {
	ID   string `json:"id,omitempty"`
	Size []int  `json:"size,omitempty"`
}

// Button is a clickable Rich Presence button (Discord allows at most two).
type Button struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}
