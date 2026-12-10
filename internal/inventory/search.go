package inventory

type SearchItem struct {
	Kind   string `json:"kind" enum:"node,service,relay,member,preset,outbound,certificate,template,rule"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}
type SearchResult struct {
	Items []SearchItem `json:"items"`
}
