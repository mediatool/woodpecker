// Copyright 2026 Woodpecker Authors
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

package pipeline

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	scheduler_mocks "go.woodpecker-ci.org/woodpecker/v3/server/scheduler/mocks"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

func TestCancelForDeletedBranch(t *testing.T) {
	const branch = "gh-readonly-queue/main/pr-42-366701fde727cb7a9e7f21eb88264f59f6f9b89c"
	const commit = "366701fde727cb7a9e7f21eb88264f59f6f9b89c"

	t.Run("cancels only the active push pipelines of the deleted commit on the branch", func(t *testing.T) {
		repo := &model.Repo{ID: 1, CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPush}}
		running := &model.Pipeline{ID: 20, Number: 10, Status: model.StatusRunning, Event: model.EventPush, Branch: branch, Commit: commit}
		pending := &model.Pipeline{ID: 21, Number: 11, Status: model.StatusPending, Event: model.EventPush, Branch: branch, Commit: commit}
		otherBranch := &model.Pipeline{ID: 22, Number: 12, Status: model.StatusRunning, Event: model.EventPush, Branch: "gh-readonly-queue/main/pr-43-2f780193b136b72bfea4eeb640786a8c4450c7a2", Commit: commit}
		otherEvent := &model.Pipeline{ID: 23, Number: 13, Status: model.StatusRunning, Event: model.EventManual, Branch: branch, Commit: commit}
		pushedAgain := &model.Pipeline{ID: 24, Number: 14, Status: model.StatusPending, Event: model.EventPush, Branch: branch, Commit: "2f780193b136b72bfea4eeb640786a8c4450c7a2"}

		s := store_mocks.NewMockStore(t)
		scheduler := scheduler_mocks.NewMockScheduler(t)
		previous := server.Config.Services.Scheduler
		server.Config.Services.Scheduler = scheduler
		t.Cleanup(func() { server.Config.Services.Scheduler = previous })

		s.EXPECT().GetActivePipelineList(repo).Return([]*model.Pipeline{running, pending, otherBranch, otherEvent, pushedAgain}, nil).Once()
		s.EXPECT().WorkflowGetTree(mock.Anything).Return([]*model.Workflow{}, nil)
		scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything).Return(nil)
		scheduler.EXPECT().PublishPipelineEvent(mock.Anything, repo, mock.Anything).Return(nil)
		var canceled []int64
		s.EXPECT().UpdatePipeline(mock.MatchedBy(func(pipeline *model.Pipeline) bool {
			return pipeline.CancelInfo != nil && pipeline.CancelInfo.BranchDeleted
		})).Run(func(pipeline *model.Pipeline) {
			canceled = append(canceled, pipeline.ID)
		}).Return(nil)

		require.NoError(t, CancelForDeletedBranch(t.Context(), nil, s, repo, nil, branch, commit))
		assert.ElementsMatch(t, []int64{running.ID, pending.ID}, canceled)
	})

	t.Run("leaves pipelines alone when the repo does not cancel previous push pipelines", func(t *testing.T) {
		repo := &model.Repo{ID: 1, CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPull}}

		require.NoError(t, CancelForDeletedBranch(t.Context(), nil, store_mocks.NewMockStore(t), repo, nil, branch, commit))
	})
}

func TestStartCancelsPipelineWhoseBranchWasDeletedDuringCreation(t *testing.T) {
	const commit = "366701fde727cb7a9e7f21eb88264f59f6f9b89c"

	tests := []struct {
		name          string
		event         model.WebhookEvent
		branch        string
		deletedCommit string
		createdIn     time.Duration
		canceled      bool
	}{
		{name: "created before the branch was deleted", event: model.EventPush, branch: "deleted-during-creation", deletedCommit: commit, createdIn: -5 * time.Second, canceled: true},
		{name: "pushed again after the branch was deleted", event: model.EventPush, branch: "pushed-again", deletedCommit: commit, createdIn: 5 * time.Second},
		{name: "another commit of the branch was deleted", event: model.EventPush, branch: "other-commit", deletedCommit: "2f780193b136b72bfea4eeb640786a8c4450c7a2", createdIn: -5 * time.Second},
		{name: "manual pipeline of the deleted commit", event: model.EventManual, branch: "manual-pipeline", deletedCommit: commit, createdIn: -5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &model.Repo{ID: 1, OrgID: 2, CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPush}}
			created := &model.Pipeline{
				ID: 20, Number: 10, Status: model.StatusPending, Event: tt.event,
				Branch: tt.branch, Commit: commit, Created: time.Now().Add(tt.createdIn).Unix(),
			}

			s := store_mocks.NewMockStore(t)
			scheduler := scheduler_mocks.NewMockScheduler(t)
			previous := server.Config.Services.Scheduler
			server.Config.Services.Scheduler = scheduler
			t.Cleanup(func() { server.Config.Services.Scheduler = previous })

			s.EXPECT().GetActivePipelineList(repo).Return([]*model.Pipeline{}, nil)
			s.EXPECT().OrgGet(repo.OrgID).Return(&model.Org{ID: repo.OrgID}, nil).Once()
			scheduler.EXPECT().StartPipeline(mock.Anything, repo, created, mock.Anything).Return(nil).Once()
			if tt.canceled {
				s.EXPECT().WorkflowGetTree(mock.Anything).Return([]*model.Workflow{}, nil)
				scheduler.EXPECT().CancelWorkflows(mock.Anything, mock.Anything).Return(nil)
				scheduler.EXPECT().PublishPipelineEvent(mock.Anything, repo, mock.Anything).Return(nil)
				s.EXPECT().UpdatePipeline(mock.MatchedBy(func(pipeline *model.Pipeline) bool {
					return pipeline.ID == created.ID && pipeline.Status == model.StatusCanceled && pipeline.CancelInfo.BranchDeleted
				})).Return(nil).Once()
				s.EXPECT().GetPipeline(created.ID).Return(&model.Pipeline{ID: created.ID, Status: model.StatusCanceled}, nil).Once()
			}

			require.NoError(t, CancelForDeletedBranch(t.Context(), nil, s, repo, nil, tt.branch, tt.deletedCommit))
			started, err := start(t.Context(), nil, s, created, nil, repo, nil)

			require.NoError(t, err)
			if tt.canceled {
				assert.Equal(t, model.StatusCanceled, started.Status)
			} else {
				assert.Equal(t, model.StatusPending, started.Status)
			}
		})
	}
}

func TestDeletedBranchIsForgottenAfterAWhile(t *testing.T) {
	const commit = "366701fde727cb7a9e7f21eb88264f59f6f9b89c"
	repo := &model.Repo{ID: 1, CancelPreviousPipelineEvents: []model.WebhookEvent{model.EventPush}}
	created := &model.Pipeline{Event: model.EventPush, Branch: "forgotten", Commit: commit, Created: time.Now().Add(-5 * time.Second).Unix()}
	s := store_mocks.NewMockStore(t)
	s.EXPECT().GetActivePipelineList(repo).Return([]*model.Pipeline{}, nil)
	t.Cleanup(func() { now = time.Now })

	require.NoError(t, CancelForDeletedBranch(t.Context(), nil, s, repo, nil, created.Branch, commit))
	assert.True(t, createdBeforeBranchDeletion(repo, created))

	now = func() time.Time { return time.Now().Add(deletedBranchMemory + time.Second) }
	require.NoError(t, CancelForDeletedBranch(t.Context(), nil, s, repo, nil, "deleted-later", commit))
	assert.False(t, createdBeforeBranchDeletion(repo, created))
}
