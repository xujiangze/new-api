package constant

var StreamingTimeout int

const (
	DefaultRelayCancelUsageTimeout            = 300
	MaxRelayCancelUsageTimeout                = 1800
	DefaultRelayCancelUsageMaxConcurrency     = 128
	MaxRelayCancelUsageMaxConcurrency         = 4096
	DefaultRelayCancelUsageUserMaxConcurrency = 8
	MaxRelayCancelUsageUserMaxConcurrency     = 128
)

// RelayCancelUsageTimeout bounds text SSE usage collection after a downstream disconnect, in seconds.
var RelayCancelUsageTimeout = DefaultRelayCancelUsageTimeout

// RelayCancelUsageMaxConcurrency bounds global concurrent cancelled text SSE streams still draining upstream.
var RelayCancelUsageMaxConcurrency = DefaultRelayCancelUsageMaxConcurrency

// RelayCancelUsageUserMaxConcurrency bounds per-user concurrent cancelled text SSE streams still draining upstream; 0 disables the per-user cap.
var RelayCancelUsageUserMaxConcurrency = DefaultRelayCancelUsageUserMaxConcurrency
var DifyDebug bool
var MaxFileDownloadMB int
var StreamScannerMaxBufferMB int
var ForceStreamOption bool
var CountToken bool
var GetMediaToken bool
var GetMediaTokenNotStream bool
var UpdateTask bool
var MaxRequestBodyMB int

// PluginMemoryLimitMB is the memory the JavaScript of one plugin hook call may
// keep, in MiB; 0 means no limit.
var PluginMemoryLimitMB = 512

var AnonymousRequestBodyLimitKB int
var AzureDefaultAPIVersion string
var NotifyLimitCount int
var NotificationLimitDurationMinute int
var GenerateDefaultToken bool
var ErrorLogEnabled bool
var TaskQueryLimit int
var TaskTimeoutMinutes int
var TaskPollMaxFailures = 20
var TaskPluginProtocolTimeoutSeconds int
var TaskPluginProtocolTickMilliseconds int
var TaskPluginProtocolTickJitterMilliseconds int
var TaskPluginProtocolHeartbeatSeconds int

// temporary variable for sora patch, will be removed in future
var TaskPricePatches []string

// TrustedRedirectDomains is a list of trusted domains for redirect URL validation.
// Domains support subdomain matching (e.g., "example.com" matches "sub.example.com").
var TrustedRedirectDomains []string
