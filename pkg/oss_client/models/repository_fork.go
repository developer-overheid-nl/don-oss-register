package models

type RepositoryForkType string

// Repository types the crawler sends in RepositoryInput.Type. The code hosting
// provider says whether a repository is a fork or a (pull) mirror; a
// repository that is neither has no type.
const (
	RepositoryInputTypeFork   = "FORK"
	RepositoryInputTypeMirror = "MIRROR"
)

const (
	RepositoryForkTypeTechnicalFork RepositoryForkType = "TECHNICAL_FORK"
	RepositoryForkTypeVariantFork   RepositoryForkType = "VARIANT_FORK"
	RepositoryForkTypeGitFork       RepositoryForkType = "GIT_FORK"
	RepositoryForkTypeURLMistake    RepositoryForkType = "URL_MISTAKE"
	RepositoryForkTypeMirror        RepositoryForkType = "MIRROR"
)
