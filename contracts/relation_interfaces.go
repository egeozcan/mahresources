package contracts

import (
	"mahresources/models"
	"mahresources/models/query_models"
)

type RelationshipWriter interface {
	EditRelation(query query_models.GroupRelationshipQuery) (*models.GroupRelation, error)
	AddRelation(fromGroupId, toGroupId, relationTypeId uint, name, description string) (*models.GroupRelation, error)
	AddRelationType(query *query_models.RelationshipTypeEditorQuery) (*models.GroupRelationType, error)
	EditRelationType(query *query_models.RelationshipTypeEditorQuery) (*models.GroupRelationType, error)
	EditRelationWithOptions(query query_models.GroupRelationshipQuery, opts query_models.RelationEditOptions) (*models.GroupRelation, error)
	EditRelationTypeWithOptions(query *query_models.RelationshipTypeEditorQuery, opts query_models.RelationEditOptions) (*models.GroupRelationType, error)
	GetRelation(id uint) (*models.GroupRelation, error)
	GetRelationType(id uint) (*models.GroupRelationType, error)
}

type RelationshipReader interface {
	GetRelationTypes(offset int, maxResults int, query *query_models.RelationshipTypeQuery) ([]*models.GroupRelationType, error)
}

type RelationshipDeleter interface {
	DeleteRelationship(relationshipId uint) error
	DeleteRelationshipType(relationshipTypeId uint) error
}
