// Package dynamotest gives tests a fresh table on DynamoDB Local, so
// conditions, transactions and indexes are the real ones:
//
//	docker run -d --name report-dynamo -m 512m -p 127.0.0.1:8021:8000 amazon/dynamodb-local
package dynamotest

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// New creates a table shaped like terraform's (keep the two in step) and
// returns a client for it. No DynamoDB Local fails the test, never skips it.
func New(t *testing.T) (*dynamodb.Client, string) {
	t.Helper()
	url := os.Getenv("DYNAMODB_LOCAL")
	if url == "" {
		url = "http://localhost:8021"
	}
	db := dynamodb.New(dynamodb.Options{
		BaseEndpoint: &url, Region: "us-east-2",
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "local", SecretAccessKey: "local"}, nil
		}),
	})
	table := fmt.Sprintf("t%d", time.Now().UnixNano())
	attr := func(name string) types.AttributeDefinition {
		return types.AttributeDefinition{AttributeName: &name, AttributeType: types.ScalarAttributeTypeS}
	}
	index := func(name, hash string, project ...string) types.GlobalSecondaryIndex {
		return types.GlobalSecondaryIndex{
			IndexName: &name,
			KeySchema: []types.KeySchemaElement{
				{AttributeName: &hash, KeyType: types.KeyTypeHash},
				{AttributeName: aws.String("id"), KeyType: types.KeyTypeRange},
			},
			Projection: &types.Projection{ProjectionType: types.ProjectionTypeInclude, NonKeyAttributes: append(project, "app", "kind", "title", "reply", "unread", "created_at")},
		}
	}
	_, err := db.CreateTable(t.Context(), &dynamodb.CreateTableInput{
		TableName: &table, BillingMode: types.BillingModePayPerRequest,
		KeySchema:              []types.KeySchemaElement{{AttributeName: aws.String("pk"), KeyType: types.KeyTypeHash}},
		AttributeDefinitions:   []types.AttributeDefinition{attr("pk"), attr("id"), attr("sub"), attr("status")},
		GlobalSecondaryIndexes: []types.GlobalSecondaryIndex{index("by_status", "status", "sub"), index("by_sub", "sub", "status")},
	})
	if err != nil {
		t.Fatalf("DynamoDB Local at %s: %v (see the package comment)", url, err)
	}
	t.Cleanup(func() {
		_, _ = db.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: &table})
	})
	return db, table
}
