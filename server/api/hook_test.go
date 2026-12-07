// Copyright 2024 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package api_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
	manager_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	registry_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/registry/mocks"
	secret_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/secret/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

func TestHook(t *testing.T) {
	gin.SetMode(gin.TestMode)

	_manager := manager_mocks.NewMockManager(t)
	_forge := forge_mocks.NewMockForge(t)
	_store := store_mocks.NewMockStore(t)
	_configService := config_service_mocks.NewMockService(t)
	_secretService := secret_service_mocks.NewMockService(t)
	_registryService := registry_service_mocks.NewMockService(t)
	server.Config.Services.Manager = _manager
	server.Config.Permissions.Open = true
	server.Config.Permissions.Orgs = permissions.NewOrgs(nil)
	server.Config.Permissions.Admins = permissions.NewAdmins(nil, false)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", _store)
	user := &model.User{
		ID: 123,
	}
	repo := &model.Repo{
		ID:            123,
		ForgeRemoteID: "123",
		Owner:         "owner",
		Name:          "name",
		IsActive:      true,
		UserID:        user.ID,
		WebhookSecret: "secret-123-this-is-a-secret",
	}
	pipeline := &model.Pipeline{
		ID:     123,
		RepoID: repo.ID,
		Event:  model.EventPush,
	}

	repoToken := token.New(token.HookToken)
	repoToken.Set("repo-id", fmt.Sprintf("%d", repo.ID))
	signedToken, err := repoToken.Sign("secret-123-this-is-a-secret")
	assert.NoError(t, err)

	header := http.Header{}
	header.Set("Authorization", fmt.Sprintf("Bearer %s", signedToken))
	c.Request = &http.Request{
		Header: header,
		URL: &url.URL{
			Scheme: "https",
		},
	}

	_manager.On("ForgeFromRepo", repo).Return(_forge, nil)
	_forge.On("Hook", mock.Anything, mock.Anything, repo.WebhookSecret).Return(repo, pipeline, nil)
	_store.On("GetRepo", repo.ID).Return(repo, nil)
	_store.On("GetUser", user.ID).Return(user, nil)
	_store.On("UpdateRepo", repo).Return(nil)
	_store.On("CreatePipeline", mock.Anything).Return(nil)
	_manager.On("ConfigServiceFromRepo", repo).Return(_configService)
	_configService.On("Fetch", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	_forge.On("Netrc", mock.Anything, mock.Anything).Return(&model.Netrc{}, nil)
	_store.On("GetPipelineLastBefore", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	_manager.On("SecretServiceFromRepo", repo).Return(_secretService)
	_secretService.On("SecretListPipeline", mock.Anything, repo, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	_manager.On("RegistryServiceFromRepo", repo).Return(_registryService)
	_registryService.On("RegistryListPipeline", mock.Anything, repo, mock.Anything, mock.Anything).Return(nil, nil)
	_manager.On("EnvironmentService").Return(nil)
	_store.On("DeletePipeline", mock.Anything).Return(nil)

	api.PostHook(c)

	assert.Equal(t, http.StatusNoContent, c.Writer.Status())
	assert.Equal(t, "true", w.Header().Get("Pipeline-Filtered"))
}

func TestHookCancelsPipelinesOfDeletedBranch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldManager := server.Config.Services.Manager
	oldScheduler := server.Config.Services.Scheduler
	t.Cleanup(func() {
		server.Config.Services.Manager = oldManager
		server.Config.Services.Scheduler = oldScheduler
	})

	const branch = "gh-readonly-queue/main/pr-42-366701fde727cb7a9e7f21eb88264f59f6f9b89c"
	const commit = "366701fde727cb7a9e7f21eb88264f59f6f9b89c"
	_manager := manager_mocks.NewMockManager(t)
	_forge := forge_mocks.NewMockForge(t)
	_store := store_mocks.NewMockStore(t)
	_scheduler := scheduler_mocks.NewMockScheduler(t)
	server.Config.Services.Manager = _manager
	server.Config.Services.Scheduler = _scheduler
	user := &model.User{ID: 123}
	repo := &model.Repo{
		ID:                           1,
		ForgeID:                      1,
		ForgeRemoteID:                "123",
		IsActive:                     true,
		UserID:                       user.ID,
		WebhookSecret:                "repo-secret",
		CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPush},
	}
	running := &model.Pipeline{ID: 20, Number: 10, Status: model.StatusRunning, Event: model.EventPush, Branch: branch, Commit: commit}

	_store.On("GetRepoForgeID", int64(1), model.ForgeRemoteID("123")).Return(repo, nil)
	_manager.On("ForgeFromRepo", repo).Return(_forge, nil)
	_forge.On("Hook", mock.Anything, mock.Anything, "repo-secret").Return(repo, &model.Pipeline{Branch: branch, Commit: commit, BranchDeleted: true}, nil)
	_store.On("GetUser", user.ID).Return(user, nil)
	_store.On("UpdateRepo", repo).Return(nil)
	_store.On("GetActivePipelineList", repo).Return([]*model.Pipeline{running}, nil).Once()
	_store.On("WorkflowGetTree", mock.Anything).Return([]*model.Workflow{}, nil)
	_scheduler.On("CancelWorkflows", mock.Anything, mock.Anything).Return(nil)
	_scheduler.On("PublishPipelineEvent", mock.Anything, repo, mock.Anything).Return(nil)
	_store.On("UpdatePipeline", mock.MatchedBy(func(p *model.Pipeline) bool {
		return p.ID == running.ID && p.Status == model.StatusCanceled
	})).Return(nil).Once()

	hookToken := token.New(token.HookToken)
	hookToken.Set("repo-forge-remote-id", "123")
	hookToken.Set("forge-id", "1")
	signedToken, err := hookToken.Sign("repo-secret")
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", _store)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/hook", nil)
	c.Request.Header.Set("Authorization", "Bearer "+signedToken)

	api.PostHook(c)

	assert.Equal(t, http.StatusNoContent, c.Writer.Status())
}

func TestHookOfDeletedBranchAnswersBeforeSlowCancelFinishes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldManager := server.Config.Services.Manager
	oldSyncTimeout := server.Config.Server.WebhookSyncTimeout
	t.Cleanup(func() {
		server.Config.Services.Manager = oldManager
		server.Config.Server.WebhookSyncTimeout = oldSyncTimeout
	})

	_manager := manager_mocks.NewMockManager(t)
	_forge := forge_mocks.NewMockForge(t)
	_store := store_mocks.NewMockStore(t)
	server.Config.Services.Manager = _manager
	server.Config.Server.WebhookSyncTimeout = time.Millisecond
	user := &model.User{ID: 123}
	repo := &model.Repo{
		ID:                           1,
		ForgeID:                      1,
		ForgeRemoteID:                "123",
		IsActive:                     true,
		UserID:                       user.ID,
		WebhookSecret:                "repo-secret",
		CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPush},
	}

	answered := make(chan struct{})
	canceled := make(chan struct{})
	_store.On("GetRepoForgeID", int64(1), model.ForgeRemoteID("123")).Return(repo, nil)
	_manager.On("ForgeFromRepo", repo).Return(_forge, nil)
	_forge.On("Hook", mock.Anything, mock.Anything, "repo-secret").Return(repo, &model.Pipeline{Branch: "slow-cancel", Commit: "366701fde727cb7a9e7f21eb88264f59f6f9b89c", BranchDeleted: true}, nil)
	_store.On("GetUser", user.ID).Return(user, nil)
	_store.On("UpdateRepo", repo).Return(nil)
	_store.On("GetActivePipelineList", repo).Run(func(mock.Arguments) {
		select {
		case <-answered:
		case <-time.After(5 * time.Second):
		}
		close(canceled)
	}).Return([]*model.Pipeline{}, nil).Once()

	hookToken := token.New(token.HookToken)
	hookToken.Set("repo-forge-remote-id", "123")
	hookToken.Set("forge-id", "1")
	signedToken, err := hookToken.Sign("repo-secret")
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", _store)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/hook", nil)
	c.Request.Header.Set("Authorization", "Bearer "+signedToken)

	api.PostHook(c)
	close(answered)

	assert.Equal(t, http.StatusAccepted, c.Writer.Status())
	<-canceled
}

func TestHookOfDeletedBranchReportsFailedCancel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldManager := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = oldManager })

	_manager := manager_mocks.NewMockManager(t)
	_forge := forge_mocks.NewMockForge(t)
	_store := store_mocks.NewMockStore(t)
	server.Config.Services.Manager = _manager
	user := &model.User{ID: 123}
	repo := &model.Repo{
		ID:                           1,
		ForgeID:                      1,
		ForgeRemoteID:                "123",
		IsActive:                     true,
		UserID:                       user.ID,
		WebhookSecret:                "repo-secret",
		CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPush},
	}

	_store.On("GetRepoForgeID", int64(1), model.ForgeRemoteID("123")).Return(repo, nil)
	_manager.On("ForgeFromRepo", repo).Return(_forge, nil)
	_forge.On("Hook", mock.Anything, mock.Anything, "repo-secret").Return(repo, &model.Pipeline{Branch: "failed-cancel", Commit: "366701fde727cb7a9e7f21eb88264f59f6f9b89c", BranchDeleted: true}, nil)
	_store.On("GetUser", user.ID).Return(user, nil)
	_store.On("UpdateRepo", repo).Return(nil)
	_store.On("GetActivePipelineList", repo).Return(nil, errors.New("store is down")).Once()

	hookToken := token.New(token.HookToken)
	hookToken.Set("repo-forge-remote-id", "123")
	hookToken.Set("forge-id", "1")
	signedToken, err := hookToken.Sign("repo-secret")
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", _store)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/hook", nil)
	c.Request.Header.Set("Authorization", "Bearer "+signedToken)

	api.PostHook(c)

	assert.Equal(t, http.StatusInternalServerError, c.Writer.Status())
}

func TestHookRejectsInvalidSignature(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldManager := server.Config.Services.Manager
	t.Cleanup(func() { server.Config.Services.Manager = oldManager })

	_manager := manager_mocks.NewMockManager(t)
	_forge := forge_mocks.NewMockForge(t)
	_store := store_mocks.NewMockStore(t)
	server.Config.Services.Manager = _manager
	repo := &model.Repo{ID: 1, ForgeID: 1, ForgeRemoteID: "123", WebhookSecret: "repo-secret"}
	_store.On("GetRepoForgeID", int64(1), model.ForgeRemoteID("123")).Return(repo, nil)
	_manager.On("ForgeFromRepo", repo).Return(_forge, nil)
	_forge.On("Hook", mock.Anything, mock.Anything, "repo-secret").Return(nil, nil, types.ErrInvalidWebhookSignature)

	hookToken := token.New(token.HookToken)
	hookToken.Set("repo-forge-remote-id", "123")
	hookToken.Set("forge-id", "1")
	signedToken, err := hookToken.Sign("repo-secret")
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("store", _store)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/hook", nil)
	c.Request.Header.Set("Authorization", "Bearer "+signedToken)

	api.PostHook(c)

	assert.Equal(t, http.StatusForbidden, c.Writer.Status())
}
