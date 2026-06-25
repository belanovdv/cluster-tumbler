package version

var (
	Version   = "0.1.000001"
	Commit    = "unknown"
	BuildTime = "unknown"
)

func String() string {
	return Version + " (" + Commit + ") built " + BuildTime
}
