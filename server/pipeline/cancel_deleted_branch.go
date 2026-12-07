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

package pipeline

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const deletedBranchMemory = 10 * time.Minute

type deletedBranch struct {
	repoID int64
	branch string
	commit string
}

var (
	now = time.Now

	deletedBranches = struct {
		sync.Mutex
		deletedAt map[deletedBranch]time.Time
	}{deletedAt: make(map[deletedBranch]time.Time)}
)

// CancelForDeletedBranch cancels the active push pipelines of the commit a
// branch pointed to when the forge reported it deleted, in repos that cancel
// previous push pipelines. A pipeline of that commit that is still being
// created is canceled once it starts.
func CancelForDeletedBranch(ctx context.Context, _forge forge.Forge, _store store.Store, repo *model.Repo, user *model.User, branch, commit string) error {
	if !slices.Contains(repo.CancelPreviousPipelineEvents, model.EventPush) {
		return nil
	}

	rememberDeletedBranch(repo, branch, commit)

	activePipelines, err := _store.GetActivePipelineList(repo)
	if err != nil {
		return err
	}

	for _, active := range activePipelines {
		if active.Event != model.EventPush || active.Branch != branch || active.Commit != commit {
			continue
		}

		if err := Cancel(ctx, _forge, _store, repo, user, active, &model.CancelInfo{BranchDeleted: true}); err != nil {
			log.Error().Err(err).Str("branch", branch).Int64("id", active.ID).Msg("failed to cancel pipeline of deleted branch")
			continue
		}
		log.Info().Str("repo", repo.FullName).Str("branch", branch).Int64("number", active.Number).Msg("canceled pipeline of deleted branch")
	}

	return nil
}

func rememberDeletedBranch(repo *model.Repo, branch, commit string) {
	deletedBranches.Lock()
	defer deletedBranches.Unlock()

	for deleted, deletedAt := range deletedBranches.deletedAt {
		if now().Sub(deletedAt) > deletedBranchMemory {
			delete(deletedBranches.deletedAt, deleted)
		}
	}
	deletedBranches.deletedAt[deletedBranch{repoID: repo.ID, branch: branch, commit: commit}] = now()
}

func createdBeforeBranchDeletion(repo *model.Repo, pipeline *model.Pipeline) bool {
	if pipeline.Event != model.EventPush {
		return false
	}

	deletedBranches.Lock()
	defer deletedBranches.Unlock()

	deletedAt, deleted := deletedBranches.deletedAt[deletedBranch{repoID: repo.ID, branch: pipeline.Branch, commit: pipeline.Commit}]
	return deleted && pipeline.Created <= deletedAt.Unix()
}

func cancelStartedForDeletedBranch(ctx context.Context, _forge forge.Forge, _store store.Store, repo *model.Repo, user *model.User, started *model.Pipeline) (*model.Pipeline, error) {
	if err := Cancel(ctx, _forge, _store, repo, user, started, &model.CancelInfo{BranchDeleted: true}); err != nil {
		return nil, err
	}
	log.Info().Str("repo", repo.FullName).Str("branch", started.Branch).Int64("number", started.Number).Msg("canceled pipeline of branch deleted during its creation")

	return _store.GetPipeline(started.ID)
}
