package models

type GitOrganisationInput struct {
	Url             string `json:"url"`
	OrganisationUri string `json:"organisationUri"`
}

type GitOrganisatie struct {
	Id             string        `gorm:"column:id;primaryKey" json:"id"`
	Organisation   *Organisation `json:"organisation,omitempty" gorm:"foreignKey:OrganisationID;references:Uri"`
	OrganisationID *string       `json:"organisationId,omitempty" gorm:"column:organisation_id"`
	Url            string        `json:"url" gorm:"column:url;uniqueIndex"`
}

type GitOrganisatieSummary struct {
	Id           string        `gorm:"column:id;primaryKey" json:"id"`
	Organisation *Organisation `json:"organisation,omitempty" gorm:"foreignKey:OrganisationID;references:Uri"`
	Url          string        `json:"url"`
}

type ListGitOrganisationsParams struct {
	Page         int
	PerPage      int
	Organisation []string
}
