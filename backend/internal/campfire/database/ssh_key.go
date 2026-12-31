package database

// UserSSHKey binds a named SFTP public-key fingerprint to one profile.
type UserSSHKey struct {
	ID          int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID      int64  `gorm:"not null;uniqueIndex:uidx_user_ssh_keys_user_fingerprint" json:"-"`
	User        User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Name        string `gorm:"type:text;not null" json:"name"`
	Fingerprint string `gorm:"type:text;not null;uniqueIndex:uidx_user_ssh_keys_user_fingerprint" json:"fingerprint"`
}
