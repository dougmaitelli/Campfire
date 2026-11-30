package database

// UserSSHKey binds a named SFTP public-key fingerprint to one profile.
type UserSSHKey struct {
	ID          int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID      int64  `gorm:"not null;uniqueIndex:user_ssh_fingerprint" json:"-"`
	User        User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Name        string `gorm:"type:text;not null" json:"name"`
	Fingerprint string `gorm:"type:text;not null;uniqueIndex:user_ssh_fingerprint" json:"fingerprint"`
}
