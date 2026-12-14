//go:build !production

package devfixture

// Fixed identities use the same format as generated IDs and keep screenshots stable.
const (
	MinecraftEmberID        = "K7MV6Q2XJ4RTPA5N3DZBHUYECI"
	CurrentMinecraftEmberID = "R3QX7M5V2KJH6TZ4NACDWEYBPI"
)

// SeedMarker records one-time additions to the persistent sample world.
type SeedMarker struct {
	ID int `gorm:"primaryKey;autoIncrement:false"`
}
