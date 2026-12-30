package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

// fakeSecrets answers by version stage; a missing stage is ResourceNotFound.
type fakeSecrets map[string]any // string value, nil SecretString, or error

func (f fakeSecrets) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	switch v := f[*in.VersionStage].(type) {
	case string:
		return &secretsmanager.GetSecretValueOutput{SecretString: &v}, nil
	case error:
		return nil, v
	case nil:
		if _, ok := f[*in.VersionStage]; ok {
			return &secretsmanager.GetSecretValueOutput{}, nil
		}
	}
	return nil, &smtypes.ResourceNotFoundException{}
}

func TestOriginVerify(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name string
		sm   fakeSecrets
		want []string // nil = error
	}{
		{"current and previous", fakeSecrets{"AWSCURRENT": "new", "AWSPREVIOUS": "old"}, []string{"new", "old"}},
		{"never rotated", fakeSecrets{"AWSCURRENT": "new"}, []string{"new"}},
		{"blank previous is skipped", fakeSecrets{"AWSCURRENT": "new", "AWSPREVIOUS": " "}, []string{"new"}},
		{"blank current", fakeSecrets{"AWSCURRENT": " ", "AWSPREVIOUS": "old"}, nil},
		{"no current string", fakeSecrets{"AWSCURRENT": nil, "AWSPREVIOUS": "old"}, nil},
		{"current missing", fakeSecrets{"AWSPREVIOUS": "old"}, nil},
		{"previous fails", fakeSecrets{"AWSCURRENT": "new", "AWSPREVIOUS": boom}, nil},
	} {
		got, err := originVerify(context.Background(), tc.sm, "report-service/test/origin-verify")
		if (err != nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q %v, want %q", tc.name, got, err, tc.want)
		}
	}
	if _, err := originVerify(context.Background(), fakeSecrets{"AWSCURRENT": "new"}, ""); err == nil {
		t.Error("no secret id: want an error")
	}
}
