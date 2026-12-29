package link

// Sidebar describes a JSON-RPC plugin's buttons and optional folder item provider.
// Plugin is supplied by the core, never by the package author.
type Sidebar struct {
	Plugin  string          `json:"plugin"`
	Buttons []SidebarButton `json:"buttons,omitempty"`
	Folders bool            `json:"folders,omitempty"`
}

type SidebarButton struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	TitleEn string `json:"titleEn,omitempty"`
	Icon    string `json:"icon,omitempty"`
	Region  string `json:"region,omitempty"`
}
