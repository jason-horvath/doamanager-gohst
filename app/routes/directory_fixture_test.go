package routes

import (
	"context"
	"database/sql"
	"gohst/app/models"
)

type fixtureDirectory struct{}

func (fixtureDirectory) Stats(context.Context) (models.DirectoryStats, error) {
	return models.DirectoryStats{Companies: 1, Vendors: 1, Inventory: 1, Contacts: 1}, nil
}
func (fixtureDirectory) Companies(_ context.Context, f models.DirectoryFilter) (models.DirectoryList[models.Company], error) {
	return models.DirectoryList[models.Company]{Items: []models.Company{{Revision: 1, ID: 7, Name: "Fixture vendor", TypeID: 3, Status: 1, RowStatus: 1}}, Total: 1, Filter: f}, nil
}
func (fixtureDirectory) Company(_ context.Context, id int64) (models.Company, error) {
	if id != 7 {
		return models.Company{}, sql.ErrNoRows
	}
	return models.Company{Revision: 1, ID: 7, Name: "Fixture vendor", TypeID: 3, Status: 1, RowStatus: 1}, nil
}
func (fixtureDirectory) Contacts(_ context.Context, f models.DirectoryFilter) (models.DirectoryList[models.Contact], error) {
	return models.DirectoryList[models.Contact]{Items: []models.Contact{{Revision: 1, ID: 4, CompanyID: 7, CompanyName: "Fixture vendor", FirstName: "Contact", Email: "shared@example.test", Status: 1, RowStatus: 1}}, Total: 1, Filter: f}, nil
}
func (fixtureDirectory) Contact(_ context.Context, id int64) (models.Contact, error) {
	if id != 4 {
		return models.Contact{}, sql.ErrNoRows
	}
	return models.Contact{Revision: 1, ID: 4, CompanyID: 7, CompanyName: "Fixture vendor", FirstName: "Contact", Email: "shared@example.test", Status: 1, RowStatus: 1}, nil
}
func (fixtureDirectory) Inventory(_ context.Context, f models.DirectoryFilter) (models.DirectoryList[models.InventoryUnit], error) {
	return models.DirectoryList[models.InventoryUnit]{Items: []models.InventoryUnit{{ID: 9, CompanyID: 7, CompanyName: "Fixture vendor", UnitNumber: "UNIT-001", Status: 1, RowStatus: 1}}, Total: 1, Filter: f}, nil
}
func (fixtureDirectory) Unit(_ context.Context, id int64) (models.InventoryUnit, error) {
	if id != 9 {
		return models.InventoryUnit{}, sql.ErrNoRows
	}
	return models.InventoryUnit{ID: 9, CompanyID: 7, CompanyName: "Fixture vendor", UnitNumber: "UNIT-001", Status: 1, RowStatus: 1}, nil
}
