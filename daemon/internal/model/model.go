// Package model mirrors web/src/lib/api/types.ts field for field. It is the JSON contract
// between the daemon and the dashboard; change both together.
package model

import "time"

// ───────────────────────────── Common ─────────────────────────────

type APIError struct {
	Error APIErrorBody `json:"error"`
}

type APIErrorBody struct {
	Code          string `json:"code"`
	Message       string `json:"message"`
	RetryAfterSec int    `json:"retryAfterSec,omitempty"`
}

// ───────────────────────────── Session ─────────────────────────────

type SessionNode struct {
	Name    string `json:"name"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
	Demo    bool   `json:"demo"`
}

type Session struct {
	Authenticated bool        `json:"authenticated"`
	CSRF          string      `json:"csrf,omitempty"`
	Node          SessionNode `json:"node"`
}

type LoginRequest struct {
	Password string `json:"password"`
}

// ───────────────────────────── Node & engine ─────────────────────────────

type NodeInfo struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Version         string    `json:"version"`
	BuildkitVersion string    `json:"buildkitVersion"`
	Arch            string    `json:"arch"`
	Platform        string    `json:"platform"`
	Platforms       []string  `json:"platforms"`
	Kernel          string    `json:"kernel"`
	CPUModel        string    `json:"cpuModel"`
	CPUs            int       `json:"cpus"`
	MemoryBytes     int64     `json:"memoryBytes"`
	StartedAt       time.Time `json:"startedAt"`
	Demo            bool      `json:"demo"`
}

const (
	EngineStarting   = "starting"
	EngineRunning    = "running"
	EnginePaused     = "paused"
	EngineRestarting = "restarting"
	EngineStopped    = "stopped"
	EngineError      = "error"
)

const (
	PauseManual = "manual"
	PauseDisk   = "disk"
	PauseMemory = "memory"
)

const (
	NetIsolated = "isolated"
	NetLAN      = "lan"
	NetHost     = "host"
)

type EngineStatus struct {
	State                 string    `json:"state"`
	Message               string    `json:"message,omitempty"`
	Since                 time.Time `json:"since"`
	PauseReason           string    `json:"pauseReason,omitempty"`
	Frozen                bool      `json:"frozen"`
	GateClosed            bool      `json:"gateClosed"`
	Snapshotter           string    `json:"snapshotter"`
	NetworkMode           string    `json:"networkMode"`
	NetworkFallbackReason string    `json:"networkFallbackReason,omitempty"`
	ActiveBuilds          int       `json:"activeBuilds"`
	ActiveSteps           int       `json:"activeSteps"`
	Connections           int       `json:"connections"`
}

type LimitsCPU struct {
	TotalCores       int      `json:"totalCores"`
	LimitCores       *float64 `json:"limitCores,omitempty"`
	UsedCores        float64  `json:"usedCores"`
	ThrottledPeriods int64    `json:"throttledPeriods"`
}

type LimitsMemory struct {
	HostTotalBytes     int64  `json:"hostTotalBytes"`
	HostAvailableBytes int64  `json:"hostAvailableBytes"`
	LimitBytes         *int64 `json:"limitBytes,omitempty"`
	UsedBytes          int64  `json:"usedBytes"`
	PeakBytes          int64  `json:"peakBytes"`
	GuardActive        bool   `json:"guardActive"`
	OOMKills           int64  `json:"oomKills"`
}

type LimitsPids struct {
	Current int64  `json:"current"`
	Max     *int64 `json:"max,omitempty"`
}

type LimitsStatus struct {
	Available         bool         `json:"available"`
	UnavailableReason string       `json:"unavailableReason,omitempty"`
	CPU               LimitsCPU    `json:"cpu"`
	Memory            LimitsMemory `json:"memory"`
	Pids              LimitsPids   `json:"pids"`
}

// ───────────────────────────── Builds ─────────────────────────────

const (
	BuildRunning   = "running"
	BuildSucceeded = "succeeded"
	BuildFailed    = "failed"
	BuildCanceled  = "canceled"
)

type StepCounts struct {
	Total     int `json:"total"`
	Completed int `json:"completed"`
	Cached    int `json:"cached"`
	Errored   int `json:"errored"`
	Running   int `json:"running"`
}

type BuildSummary struct {
	ID                string     `json:"id"`
	Status            string     `json:"status"`
	Project           string     `json:"project"`
	Source            string     `json:"source,omitempty"`
	Revision          string     `json:"revision,omitempty"`
	Dirty             bool       `json:"dirty,omitempty"`
	Target            string     `json:"target,omitempty"`
	Dockerfile        string     `json:"dockerfile,omitempty"`
	Platforms         []string   `json:"platforms"`
	Frontend          string     `json:"frontend,omitempty"`
	ClientID          string     `json:"clientId,omitempty"`
	ClientName        string     `json:"clientName,omitempty"`
	StartedAt         time.Time  `json:"startedAt"`
	CompletedAt       *time.Time `json:"completedAt,omitempty"`
	DurationMs        int64      `json:"durationMs"`
	Steps             StepCounts `json:"steps"`
	Error             string     `json:"error,omitempty"`
	Warnings          int        `json:"warnings"`
	Exporters         []string   `json:"exporters"`
	LogBytes          int64      `json:"logBytes"`
	LogTruncated      bool       `json:"logTruncated,omitempty"`
	TypicalDurationMs int64      `json:"typicalDurationMs,omitempty"`
}

const (
	StepPending  = "pending"
	StepRunning  = "running"
	StepDone     = "done"
	StepCached   = "cached"
	StepError    = "error"
	StepCanceled = "canceled"
)

type StepProgress struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Current int64  `json:"current"`
	Total   int64  `json:"total"`
	Done    bool   `json:"done"`
}

type BuildStep struct {
	ID          string         `json:"id"`
	Index       int            `json:"index"`
	Name        string         `json:"name"`
	Stage       string         `json:"stage,omitempty"`
	Inputs      []string       `json:"inputs"`
	Status      string         `json:"status"`
	Cached      bool           `json:"cached"`
	StartedAt   *time.Time     `json:"startedAt,omitempty"`
	CompletedAt *time.Time     `json:"completedAt,omitempty"`
	DurationMs  int64          `json:"durationMs,omitempty"`
	Error       string         `json:"error,omitempty"`
	Progress    []StepProgress `json:"progress,omitempty"`
	LogBytes    int64          `json:"logBytes"`
	Internal    bool           `json:"internal"`
}

type BuildDetail struct {
	BuildSummary
	StepList    []BuildStep       `json:"stepList"`
	BuildArgs   map[string]string `json:"buildArgs"`
	Labels      map[string]string `json:"labels"`
	ErrorDetail string            `json:"errorDetail,omitempty"`
	Cancelable  bool              `json:"cancelable"`
}

type LogChunk struct {
	Step   string `json:"step"`
	T      int64  `json:"t"`
	Stream int    `json:"stream"`
	Data   string `json:"data"`
}

type BuildList struct {
	Items      []BuildSummary `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
	Total      int            `json:"total"`
}

type BuildLogs struct {
	Chunks    []LogChunk `json:"chunks"`
	Truncated bool       `json:"truncated"`
}

type ProjectRecent struct {
	ID         string    `json:"id"`
	DurationMs int64     `json:"durationMs"`
	OK         bool      `json:"ok"`
	At         time.Time `json:"at"`
}

type ProjectStats struct {
	Project          string          `json:"project"`
	Source           string          `json:"source,omitempty"`
	Builds           int             `json:"builds"`
	Succeeded        int             `json:"succeeded"`
	Failed           int             `json:"failed"`
	LastBuildAt      time.Time       `json:"lastBuildAt"`
	LastStatus       string          `json:"lastStatus"`
	MedianDurationMs int64           `json:"medianDurationMs"`
	Recent           []ProjectRecent `json:"recent"`
	CacheHitRate     float64         `json:"cacheHitRate"`
	Platforms        []string        `json:"platforms"`
}

// ───────────────────────────── Storage ─────────────────────────────

type DiskInfo struct {
	TotalBytes int64  `json:"totalBytes"`
	FreeBytes  int64  `json:"freeBytes"`
	UsedBytes  int64  `json:"usedBytes"`
	FSType     string `json:"fsType"`
}

type CacheTypeUsage struct {
	Type             string `json:"type"`
	Bytes            int64  `json:"bytes"`
	Count            int    `json:"count"`
	ReclaimableBytes int64  `json:"reclaimableBytes"`
}

type CacheSummary struct {
	TotalBytes       int64            `json:"totalBytes"`
	ReclaimableBytes int64            `json:"reclaimableBytes"`
	InUseBytes       int64            `json:"inUseBytes"`
	Count            int              `json:"count"`
	ByType           []CacheTypeUsage `json:"byType"`
	UpdatedAt        time.Time        `json:"updatedAt"`
}

type CacheRecord struct {
	ID          string     `json:"id"`
	Type        string     `json:"type"`
	Description string     `json:"description"`
	SizeBytes   int64      `json:"sizeBytes"`
	InUse       bool       `json:"inUse"`
	Shared      bool       `json:"shared"`
	Mutable     bool       `json:"mutable"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt,omitempty"`
	UsageCount  int64      `json:"usageCount"`
	Parents     []string   `json:"parents"`
}

type CacheRecordList struct {
	Items []CacheRecord `json:"items"`
	Total int           `json:"total"`
}

type GcPolicy struct {
	Enabled           bool  `json:"enabled"`
	MaxUsedBytes      int64 `json:"maxUsedBytes"`
	MinFreeBytes      int64 `json:"minFreeBytes"`
	ReservedBytes     int64 `json:"reservedBytes"`
	KeepDurationHours int   `json:"keepDurationHours"`
}

type DiskGuardStatus struct {
	Enabled      bool       `json:"enabled"`
	MinFreeBytes int64      `json:"minFreeBytes"`
	Tripped      bool       `json:"tripped"`
	TrippedAt    *time.Time `json:"trippedAt,omitempty"`
}

const (
	PruneUnused = "unused"
	PruneAll    = "all"
	PruneOlder  = "older"
	PruneKeep   = "keep"
	PruneTypes  = "types"
)

type PruneRequest struct {
	Scope          string   `json:"scope"`
	OlderThanHours int      `json:"olderThanHours,omitempty"`
	KeepBytes      int64    `json:"keepBytes,omitempty"`
	Types          []string `json:"types,omitempty"`
}

type PruneJob struct {
	ID             string       `json:"id"`
	State          string       `json:"state"`
	Request        PruneRequest `json:"request"`
	StartedAt      time.Time    `json:"startedAt"`
	CompletedAt    *time.Time   `json:"completedAt,omitempty"`
	ReclaimedBytes int64        `json:"reclaimedBytes"`
	RemovedRecords int          `json:"removedRecords"`
	Error          string       `json:"error,omitempty"`
	Trigger        string       `json:"trigger"`
}

type HistoryFootprint struct {
	Builds int   `json:"builds"`
	Bytes  int64 `json:"bytes"`
}

type StorageOverview struct {
	Disk        DiskInfo         `json:"disk"`
	Cache       CacheSummary     `json:"cache"`
	History     HistoryFootprint `json:"history"`
	GC          GcPolicy         `json:"gc"`
	Guard       DiskGuardStatus  `json:"guard"`
	LastPrune   *PruneJob        `json:"lastPrune,omitempty"`
	ActivePrune *PruneJob        `json:"activePrune,omitempty"`
}

// ───────────────────────────── Clients ─────────────────────────────

const (
	ClientPending = "pending"
	ClientActive  = "active"
	ClientRevoked = "revoked"
	ClientExpired = "expired"
)

type Client struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Note               string     `json:"note,omitempty"`
	Status             string     `json:"status"`
	CreatedAt          time.Time  `json:"createdAt"`
	EnrolledAt         *time.Time `json:"enrolledAt,omitempty"`
	ExpiresAt          *time.Time `json:"expiresAt,omitempty"`
	RevokedAt          *time.Time `json:"revokedAt,omitempty"`
	Fingerprint        string     `json:"fingerprint,omitempty"`
	LastSeenAt         *time.Time `json:"lastSeenAt,omitempty"`
	LastAddr           string     `json:"lastAddr,omitempty"`
	Connections        int        `json:"connections"`
	Builds             int64      `json:"builds"`
	BytesIn            int64      `json:"bytesIn"`
	BytesOut           int64      `json:"bytesOut"`
	ServerGeneratedKey bool       `json:"serverGeneratedKey,omitempty"`
}

type CaInfo struct {
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Pin         string    `json:"pin"`
	ServerName  string    `json:"serverName"`
}

type Endpoint struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Kind        string `json:"kind"`
	Public      bool   `json:"public"`
	Recommended bool   `json:"recommended"`
	Caveat      string `json:"caveat,omitempty"`
}

type ClientList struct {
	Items     []Client   `json:"items"`
	CA        CaInfo     `json:"ca"`
	Endpoints []Endpoint `json:"endpoints"`
	NodeName  string     `json:"nodeName"`
	Platform  string     `json:"platform"`
}

type CreateClientRequest struct {
	Name        string `json:"name"`
	Note        string `json:"note,omitempty"`
	ExpiresDays int    `json:"expiresDays,omitempty"`
}

type Enrollment struct {
	ClientID  string    `json:"clientId"`
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type CreateClientResponse struct {
	Client     Client     `json:"client"`
	Enrollment Enrollment `json:"enrollment"`
}

type ClientBundle struct {
	Client  Client `json:"client"`
	CaPem   string `json:"caPem"`
	CertPem string `json:"certPem"`
	KeyPem  string `json:"keyPem"`
}

// ───────────────────────────── Settings ─────────────────────────────

const (
	MemoryAuto      = "auto"
	MemoryFixed     = "fixed"
	MemoryUnlimited = "unlimited"
)

type LimitSettings struct {
	CPUPercent         int    `json:"cpuPercent"`
	MemoryMode         string `json:"memoryMode"`
	MemoryBytes        int64  `json:"memoryBytes"`
	MemoryReserveBytes int64  `json:"memoryReserveBytes"`
	MaxParallelism     int    `json:"maxParallelism"`
}

type NotifyTarget struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	URL            string   `json:"url"`
	Enabled        bool     `json:"enabled"`
	Events         []string `json:"events"`
	MinDurationSec int      `json:"minDurationSec"`
	Secret         string   `json:"secret,omitempty"`
	HasSecret      bool     `json:"hasSecret,omitempty"`
	Token          string   `json:"token,omitempty"`
	HasToken       bool     `json:"hasToken,omitempty"`
}

type DiskGuardSettings struct {
	Enabled      bool  `json:"enabled"`
	MinFreeBytes int64 `json:"minFreeBytes"`
}

type NetworkSettings struct {
	Mode string `json:"mode"`
}

type HistorySettings struct {
	MaxBuilds           int   `json:"maxBuilds"`
	MaxAgeDays          int   `json:"maxAgeDays"`
	MaxLogBytesPerBuild int64 `json:"maxLogBytesPerBuild"`
}

type Settings struct {
	NodeName       string            `json:"nodeName"`
	Limits         LimitSettings     `json:"limits"`
	GC             GcPolicy          `json:"gc"`
	DiskGuard      DiskGuardSettings `json:"diskGuard"`
	Network        NetworkSettings   `json:"network"`
	History        HistorySettings   `json:"history"`
	ClientCertDays int               `json:"clientCertDays"`
	Notifications  []NotifyTarget    `json:"notifications"`
}

type UpdateSettingsResponse struct {
	Settings        Settings `json:"settings"`
	RestartRequired bool     `json:"restartRequired"`
	ActiveBuilds    int      `json:"activeBuilds"`
}

// ───────────────────────────── Stats ─────────────────────────────

type Sample struct {
	T            int64   `json:"t"`
	CPU          float64 `json:"cpu"`
	Mem          int64   `json:"mem"`
	HostCPU      float64 `json:"hostCpu"`
	HostMemAvail int64   `json:"hostMemAvail"`
	IORead       int64   `json:"ioRead"`
	IOWrite      int64   `json:"ioWrite"`
	NetIn        int64   `json:"netIn"`
	NetOut       int64   `json:"netOut"`
	ActiveSteps  int     `json:"activeSteps"`
	ActiveBuilds int     `json:"activeBuilds"`
}

type SampleSeries struct {
	StepSec int      `json:"stepSec"`
	Samples []Sample `json:"samples"`
}

type DayStats struct {
	Date        string `json:"date"`
	Builds      int    `json:"builds"`
	Succeeded   int    `json:"succeeded"`
	Failed      int    `json:"failed"`
	Canceled    int    `json:"canceled"`
	DurationMs  int64  `json:"durationMs"`
	CachedSteps int    `json:"cachedSteps"`
	TotalSteps  int    `json:"totalSteps"`
}

type StatsTotals struct {
	Builds       int     `json:"builds"`
	Succeeded    int     `json:"succeeded"`
	Failed       int     `json:"failed"`
	DurationMs   int64   `json:"durationMs"`
	CacheHitRate float64 `json:"cacheHitRate"`
	SuccessRate  float64 `json:"successRate"`
}

type StatsSummary struct {
	Days     []DayStats     `json:"days"`
	Totals   StatsTotals    `json:"totals"`
	Projects []ProjectStats `json:"projects"`
}

// ───────────────────────────── Activity & alerts ─────────────────────────────

type ActivityEvent struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Level    string    `json:"level"`
	Message  string    `json:"message"`
	BuildID  string    `json:"buildId,omitempty"`
	ClientID string    `json:"clientId,omitempty"`
}

type ActivityList struct {
	Items      []ActivityEvent `json:"items"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

type Alert struct {
	ID      string `json:"id"`
	Level   string `json:"level"`
	Title   string `json:"title"`
	Message string `json:"message"`
	Href    string `json:"href,omitempty"`
}

// ───────────────────────────── Overview ─────────────────────────────

type ClientCounts struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Connected int `json:"connected"`
	Pending   int `json:"pending"`
}

type Overview struct {
	Node         NodeInfo       `json:"node"`
	Engine       EngineStatus   `json:"engine"`
	Limits       LimitsStatus   `json:"limits"`
	Disk         DiskInfo       `json:"disk"`
	Cache        CacheSummary   `json:"cache"`
	Today        DayStats       `json:"today"`
	Week         []DayStats     `json:"week"`
	ActiveBuilds []BuildSummary `json:"activeBuilds"`
	RecentBuilds []BuildSummary `json:"recentBuilds"`
	Clients      ClientCounts   `json:"clients"`
	Samples      []Sample       `json:"samples"`
	Alerts       []Alert        `json:"alerts"`
}

type EngineLogLine struct {
	At      time.Time `json:"at"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}
