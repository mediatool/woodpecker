// Copyright 2026 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package github

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-github/v93/github"
	github_mock "github.com/migueleliasweb/go-github-mock/src/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge/github/fixtures"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestHookOfDeletedBranch(t *testing.T) {
	const (
		branch = "gh-readonly-queue/main/pr-42-366701fde727cb7a9e7f21eb88264f59f6f9b89c"
		commit = "366701fde727cb7a9e7f21eb88264f59f6f9b89c"
	)

	mockStore := store_mocks.NewMockStore(t)
	mockStore.On("GetRepoNameFallback", mock.Anything, mock.Anything, mock.Anything).Return(&model.Repo{
		ID: 1, ForgeRemoteID: "1", Owner: "woodpecker-ci", Name: "woodpecker", UserID: 1,
	}, nil)
	mockStore.On("GetUser", mock.Anything).Return(&model.User{ID: 1, AccessToken: "token"}, nil)

	c := &client{API: defaultAPI, url: defaultURL}

	hookWithCommitsAhead := func(t *testing.T, aheadBy int) (*model.Repo, *model.Pipeline, error) {
		t.Helper()
		ctx := store.InjectToContext(mockedContext(
			t, t.Context(),
			github_mock.WithRequestMatchHandler(github_mock.GetReposCompareByOwnerByRepoByBasehead, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/repos/woodpecker-ci/woodpecker/compare/main..."+commit, r.URL.Path)
				writeJSON(t, w, github.CommitsComparison{AheadBy: new(aheadBy)})
			})),
		), mockStore)
		req := httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(fixtures.HookPushBranchDeleted))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", "push")
		return c.Hook(ctx, req, "")
	}

	t.Run("reports the deleted branch when its commit is not on the base branch", func(t *testing.T) {
		repo, pipeline, err := hookWithCommitsAhead(t, 1)

		require.NoError(t, err)
		require.NotNil(t, repo)
		require.NotNil(t, pipeline)
		assert.True(t, pipeline.BranchDeleted)
		assert.Equal(t, branch, pipeline.Branch)
		assert.Equal(t, commit, pipeline.Commit)
	})

	t.Run("ignores the deleted branch when its commit landed on the base branch", func(t *testing.T) {
		repo, pipeline, err := hookWithCommitsAhead(t, 0)

		assert.ErrorIs(t, err, &forge_types.ErrIgnoreEvent{})
		assert.Nil(t, repo)
		assert.Nil(t, pipeline)
	})

	t.Run("fails when it cannot look up where the commit landed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(fixtures.HookPushBranchDeleted))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", "push")

		repo, pipeline, err := c.Hook(t.Context(), req, "")

		assert.Error(t, err)
		assert.NotErrorIs(t, err, &forge_types.ErrIgnoreEvent{})
		assert.Nil(t, repo)
		assert.Nil(t, pipeline)
	})
}

func TestBaseBranchOfDeletedBranch(t *testing.T) {
	repo := &model.Repo{Branch: "main"}

	assert.Equal(t, "release/1.x", baseBranchOfDeletedBranch(repo, "gh-readonly-queue/release/1.x/pr-42-366701fde727cb7a9e7f21eb88264f59f6f9b89c"))
	assert.Equal(t, "main", baseBranchOfDeletedBranch(repo, "feature/gh-readonly-queue"))
}
