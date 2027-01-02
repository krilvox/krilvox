// Package model содержит общие типы состояния и представления для UI.
package model

import "strings"

// AppVersion — версия приложения (синхронизируется с тегом релиза).
const AppVersion = "1.0.1"

type EngineKind string

const (
	EngineWireGuard EngineKind = "wireguard"
	EngineAmneziaWG EngineKind = "amneziawg"
	EngineXray      EngineKind = "xray"
)

func (e EngineKind) Label() string {
	switch e {
	case EngineWireGuard:
		return "WireGuard"
	case EngineAmneziaWG:
		return "AmneziaWG"
	case EngineXray:
		return "Xray"
	}
	return string(e)
}

// ParseEngine понимает как собственные значения (wireguard, amneziawg, xray),
// так и старые из meta.json прежних версий (wire_guard, amnezia_wg).
func ParseEngine(s string) EngineKind {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "wireguard", "wire_guard", "wg":
		return EngineWireGuard
	case "amneziawg", "amnezia_wg", "amnezia":
		return EngineAmneziaWG
	case "xray":
		return EngineXray
	}
	return EngineWireGuard
}

type ProfileStatus string

const (
	StatusDisconnected  ProfileStatus = "disconnected"
	StatusConnecting    ProfileStatus = "connecting"
	StatusConnected     ProfileStatus = "connected"
	StatusDisconnecting ProfileStatus = "disconnecting"
	StatusError         ProfileStatus = "error"
)

type ProfileMeta struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Engine          EngineKind `json:"engine"`
	Priority        int        `json:"priority"`
	RouteOverride   []string   `json:"route_override,omitempty"`
	DNSOverride     []string   `json:"dns_override,omitempty"`
	DNSDomains      []string   `json:"dns_domains,omitempty"`
	HostMasks       []string   `json:"host_masks,omitempty"`
	SubscriptionID  string     `json:"subscription_id,omitempty"`
	SubscriptionKey string     `json:"subscription_key,omitempty"`
	CreatedAt       int64      `json:"created_at"`
	UpdatedAt       int64      `json:"updated_at"`
}

type PeerDetails struct {
	PublicKey  string   `json:"publicKey"`
	Preshared  bool     `json:"preshared"`
	AllowedIPs []string `json:"allowedIps"`
	Endpoint   string   `json:"endpoint"`
	Keepalive  int      `json:"keepalive"`
}

type XrayDetails struct {
	Protocol  string `json:"protocol"`
	Server    string `json:"server"`
	Port      int    `json:"port"`
	Transport string `json:"transport"`
	Security  string `json:"security"`
	SNI       string `json:"sni"`
	Flow      string `json:"flow"`
	SocksPort int    `json:"socksPort"`
}

type ProfileDetails struct {
	PublicKey  string       `json:"publicKey"`
	ListenPort string       `json:"listenPort"`
	Addresses  []string     `json:"addresses"`
	Peer       *PeerDetails `json:"peer,omitempty"`
	Xray       *XrayDetails `json:"xray,omitempty"`
}

type ProfileView struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Engine          EngineKind     `json:"engine"`
	EngineLabel     string         `json:"engineLabel"`
	Priority        int            `json:"priority"`
	Status          ProfileStatus  `json:"status"`
	Summary         string         `json:"summary"`
	Raw             string         `json:"raw"`
	EffectiveRoutes []string       `json:"effectiveRoutes"`
	AssignedRoutes  []string       `json:"assignedRoutes"`
	ConflictNotes   []string       `json:"conflictNotes"`
	IsIdle          bool           `json:"isIdle"`
	IsPrimary       bool           `json:"isPrimary"`
	Warnings        []string       `json:"warnings"`
	RouteOverride   []string       `json:"routeOverride"`
	DNSOverride     []string       `json:"dnsOverride"`
	DNSDomains      []string       `json:"dnsDomains"`
	HostMasks       []string       `json:"hostMasks"`
	TunnelName      string         `json:"tunnelName"`
	Error           string         `json:"error"`
	SocksPort       int            `json:"socksPort"`
	Endpoints       []string       `json:"endpoints"`
	ConfigPath      string         `json:"configPath"`
	AwgVersionHint  string         `json:"awgVersionHint"`
	RxBytes         uint64         `json:"rxBytes"`
	TxBytes         uint64         `json:"txBytes"`
	RxRateBps       float64        `json:"rxRateBps"`
	TxRateBps       float64        `json:"txRateBps"`
	LatencyMs       int            `json:"latencyMs"`
	UptimeSec       int64          `json:"uptimeSec"`
	TrafficHistory  [][2]float64   `json:"trafficHistory"`
	TrafficUpdated  bool           `json:"trafficUpdated"`
	SubscriptionID  string         `json:"subscriptionId"`
	Details         ProfileDetails `json:"details"`
}

type PlanRow struct {
	Prefix      string     `json:"prefix"`
	ProfileID   string     `json:"profileId"`
	ProfileName string     `json:"profileName"`
	Engine      EngineKind `json:"engine"`
	Rank        int        `json:"rank"`
	IsDefault   bool       `json:"isDefault"`
}

type PlanConflictView struct {
	Prefix     string `json:"prefix"`
	WinnerName string `json:"winnerName"`
	LoserName  string `json:"loserName"`
}

type PlanView struct {
	Rows        []PlanRow          `json:"rows"`
	Conflicts   []PlanConflictView `json:"conflicts"`
	PrimaryID   string             `json:"primaryId"`
	PrimaryName string             `json:"primaryName"`
	FullCover   bool               `json:"fullCover"`
	Idle        []string           `json:"idle"`
}

type SubscriptionView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Count       int    `json:"count"`
	LastUpdated int64  `json:"lastUpdated"`
	LastError   string `json:"lastError"`
	AutoUpdate  bool   `json:"autoUpdate"`
	Fetching    bool   `json:"fetching"`
}

type EngineView struct {
	Component string `json:"component"`
	Title     string `json:"title"`
	Ready     bool   `json:"ready"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Note      string `json:"note"`
	Managed   bool   `json:"managed"`
}

type LogEntry struct {
	Seq   uint64 `json:"seq"`
	Level string `json:"level"`
	Time  string `json:"time"`
	Text  string `json:"text"`
}

type Toast struct {
	ID   uint64 `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type TorCircuitHop struct {
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Country string `json:"country,omitempty"`
}

type TorCircuitView struct {
	ID   int             `json:"id"`
	Hops []TorCircuitHop `json:"hops"`
}

type WslStatus struct {
	Present          bool     `json:"present"`
	Adapter          string   `json:"adapter"`
	HostIP           string   `json:"hostIp"`
	Distros          []string `json:"distros"`
	ResolvNameserver []string `json:"resolvNameservers"`
	Note             string   `json:"note"`
}

type SpeedTestView struct {
	Running      bool    `json:"running"`
	Stage        string  `json:"stage"`
	Progress     float64 `json:"progress"`
	PingMs       int     `json:"pingMs"`
	DownloadMbps float64 `json:"downloadMbps"`
	UploadMbps   float64 `json:"uploadMbps"`
	Error        string  `json:"error"`
}

type BackendState struct {
	SpeedTest           SpeedTestView      `json:"speedTest"`
	Profiles            []ProfileView      `json:"profiles"`
	SelectedID          string             `json:"selectedId"`
	Subscriptions       []SubscriptionView `json:"subscriptions"`
	SubscriptionBusy    bool               `json:"subscriptionBusy"`
	Plan                PlanView           `json:"plan"`
	ConnectedAny        bool               `json:"connectedAny"`
	PrimaryName         string             `json:"primaryName"`
	DNS                 []string           `json:"dns"`
	Admin               bool               `json:"admin"`
	Supported           bool               `json:"supported"`
	PlatformNote        string             `json:"platformNote"`
	KillSwitchSetting   bool               `json:"killSwitchSetting"`
	AutoStartSetting    bool               `json:"autoStartSetting"`
	KillSwitchActive    bool               `json:"killSwitchActive"`
	KillSwitchError     string             `json:"killSwitchError"`
	TorEnabled          bool               `json:"torEnabled"`
	TorActive           bool               `json:"torActive"`
	TorReady            bool               `json:"torReady"`
	TorTransparent      bool               `json:"torTransparent"`
	TorTunError         string             `json:"torTunError,omitempty"`
	TorAddr             string             `json:"torAddr"`
	TorError            string             `json:"torError"`
	TorCircuits         []TorCircuitView   `json:"torCircuits"`
	Wsl                 WslStatus          `json:"wsl"`
	Engines             []EngineView       `json:"engines"`
	ManifestURL         string             `json:"manifestUrl"`
	Logs                []LogEntry         `json:"logs"`
	Busy                string             `json:"busy"`
	Toast               *Toast             `json:"toast,omitempty"`
	UpdateBusy          bool               `json:"updateBusy"`
	UpdateStatus        string             `json:"updateStatus"`
	AppVersion          string             `json:"appVersion"`
	AppUpdateBusy       bool               `json:"appUpdateBusy"`
	AppUpdateStatus     string             `json:"appUpdateStatus"`
	AppUpdateInstalling bool               `json:"appUpdateInstalling"`
	AppUpdateProgress   float64            `json:"appUpdateProgress"`
	AppUpdateStage      string             `json:"appUpdateStage"`
	LatestVersion       string             `json:"latestVersion"`
	UpdateAvailable     bool               `json:"updateAvailable"`
	ReleaseURL          string             `json:"releaseUrl"`
	ReleaseDownloadURL  string             `json:"releaseDownloadUrl"`
	Language            string             `json:"language"`
	Theme               string             `json:"theme"`
	Accent              string             `json:"accent"`
}

func (s *BackendState) Selected() *ProfileView {
	for i := range s.Profiles {
		if s.Profiles[i].ID == s.SelectedID {
			return &s.Profiles[i]
		}
	}
	return nil
}
