//go:build postgres

package api_tests

import "testing"

func TestGroupEditFormHoldsEveryRelatedGroupPostgres(t *testing.T) {
	testGroupEditFormHoldsEveryRelatedGroup(t, setupPostgresTestEnvWith(t, nil, nil))
}

func TestGroupPartialUpdateKeepsEveryRelatedGroupPostgres(t *testing.T) {
	testGroupPartialUpdateKeepsEveryRelatedGroup(t, setupPostgresTestEnvWith(t, nil, nil))
}
