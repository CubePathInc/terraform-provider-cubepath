# restshape fixtures

Copied from `testdata/restshape/` of cubepath-graphql (branch cdnlogs-f11-fixtures, commit 2fb8fab), filtered to the
routes this provider uses (`object-storage-usage`). Per route: the REST request and response, the GraphQL query,
variables and response, with the same numbers. `internal/client/graphql_test.go` checks that the GraphQL answer gives
the same `ObjectStorageUsage` as the REST body, and that the client sends the fixture query.
