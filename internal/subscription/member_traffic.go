package subscription

import "time"

// MemberTrafficQuery selects one quota. A portal query never accepts a user ID.
type MemberTrafficQuery struct {
	Kind, Granularity, TZ, Range, Month, Date string
}

// nil means no observation. Decimal strings preserve exact bytes in clients
// and allow a range to span multiple int64 billing periods.
type MemberTrafficAmounts struct {
	TotalBytes      *string `json:"total_bytes" pattern:"^[0-9]{1,22}$"`
	UploadBytes     *string `json:"upload_bytes" pattern:"^[0-9]{1,22}$"`
	DownloadBytes   *string `json:"download_bytes" pattern:"^[0-9]{1,22}$"`
	UndirectedBytes *string `json:"undirected_bytes" pattern:"^[0-9]{1,22}$"`
	EstimatedBytes  *string `json:"estimated_bytes" pattern:"^[0-9]{1,22}$"`
	DelayedBytes    *string `json:"delayed_bytes" pattern:"^[0-9]{1,22}$"`
}

type MemberTrafficItem struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	MemberTrafficAmounts
	Current       bool `json:"current"`
	HasGap        bool `json:"has_gap"`
	HasEstimate   bool `json:"has_estimate"`
	ObservedHours int  `json:"observed_hours" minimum:"0" maximum:"24"`
	ElapsedHours  int  `json:"elapsed_hours" minimum:"0" maximum:"24"`
}

type MemberTraffic struct {
	Kind           string    `json:"kind" enum:"subscription,relay"`
	Granularity    string    `json:"granularity" enum:"day,hour"`
	TZ             string    `json:"tz" enum:"UTC,Asia/Shanghai"`
	Start          time.Time `json:"start"`
	End            time.Time `json:"end"`
	ServerTime     time.Time `json:"server_time"`
	AvailableFrom  time.Time `json:"available_from"`
	AvailableKinds []string  `json:"available_kinds" nullable:"false" minItems:"1" maxItems:"2"`
	MemberTrafficAmounts
	Items []MemberTrafficItem `json:"items" nullable:"false" minItems:"1" maxItems:"31"`
}
