package mcpapps

// Visibility controls whether the model or the App can access a tool.
type Visibility string

const (
	VisibilityModel Visibility = "model"
	VisibilityApp   Visibility = "app"
)

type ToolMeta struct {
	ResourceURI string `json:"resourceUri,omitempty"`
	// Nil uses the host default. An empty slice explicitly hides the tool.
	Visibility []Visibility `json:"visibility,omitzero"`
}

type ResourceCSP struct {
	ConnectDomains  []string `json:"connectDomains,omitzero"`
	ResourceDomains []string `json:"resourceDomains,omitzero"`
	FrameDomains    []string `json:"frameDomains,omitzero"`
	BaseURIDomains  []string `json:"baseUriDomains,omitzero"`
}

// Permissions uses pointers so absent differs from the empty object that
// requests a browser permission. The host decides whether to grant it.
type ResourcePermissions struct {
	Camera         *struct{} `json:"camera,omitempty"`
	Microphone     *struct{} `json:"microphone,omitempty"`
	Geolocation    *struct{} `json:"geolocation,omitempty"`
	ClipboardWrite *struct{} `json:"clipboardWrite,omitempty"`
}

type ResourceMeta struct {
	CSP           *ResourceCSP         `json:"csp,omitempty"`
	Permissions   *ResourcePermissions `json:"permissions,omitempty"`
	Domain        string               `json:"domain,omitempty"`
	PrefersBorder *bool                `json:"prefersBorder,omitempty"`
}

type UICapability struct {
	MIMETypes []string `json:"mimeTypes,omitzero"`
}

// GetUICapability retrieves the extension settings, as getUiCapability does.
// It does not require HTML support; SupportsUI checks the MIME declaration.
func GetUICapability(capabilities map[string]any) (map[string]any, bool) {
	extensions, _ := capabilities["extensions"].(map[string]any)
	settings, ok := extensions[ExtensionID].(map[string]any)
	return settings, ok && settings != nil
}
