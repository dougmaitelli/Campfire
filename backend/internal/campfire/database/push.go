package database

// PushSubscription belongs to an account, not to an expiring login cookie.
// Hash and provider remember the authorizing login for explicit revocation.
type PushSubscription struct {
	ID                int64  `gorm:"primaryKey;autoIncrement"`
	EndpointDigest    string `gorm:"size:64;not null;uniqueIndex:uidx_push_subscriptions_endpoint_digest"`
	Endpoint          string `gorm:"type:text;not null" json:"-"`
	P256dh            string `gorm:"type:text;not null" json:"-"`
	Auth              string `gorm:"type:text;not null" json:"-"`
	SessionHash       string `gorm:"column:hash;type:text;not null;index" json:"-"`
	Provider          string `gorm:"type:text;not null" json:"-"`
	UserID            int64  `gorm:"not null;index"`
	User              User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	CredentialVersion int64  `gorm:"not null" json:"-"`
}

// PushJob keeps no credentials or message copies. Either parent can cancel it.
type PushJob struct {
	ID             int64            `gorm:"primaryKey;autoIncrement"`
	NotificationID int64            `gorm:"not null;uniqueIndex:uidx_push_jobs_recipient"`
	Notification   Notification     `gorm:"foreignKey:NotificationID;constraint:OnDelete:CASCADE"`
	SubscriptionID int64            `gorm:"not null;uniqueIndex:uidx_push_jobs_recipient;index"`
	Subscription   PushSubscription `gorm:"foreignKey:SubscriptionID;constraint:OnDelete:CASCADE"`
	Attempts       int              `gorm:"not null;default:0"`
	NextAttemptAt  int64            `gorm:"not null;index"`
	ExpiresAt      int64            `gorm:"not null;index"`
	Lease          string           `gorm:"type:text;not null;default:''"`
}
