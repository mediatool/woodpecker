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
	"context"
	"errors"
	"regexp"

	"github.com/google/go-github/v93/github"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

var mergeQueueBranch = regexp.MustCompile(`^gh-readonly-queue/(.+)/pr-\d+-[0-9a-f]+$`)

func baseBranchOfDeletedBranch(repo *model.Repo, branch string) string {
	if match := mergeQueueBranch.FindStringSubmatch(branch); match != nil {
		return match[1]
	}
	return repo.Branch
}

// commitOfDeletedBranchIsOnBaseBranch reports whether the commit a deleted
// branch pointed to lives on in its base branch, as it does after a merge.
func (c *client) commitOfDeletedBranchIsOnBaseBranch(ctx context.Context, tmpRepo *model.Repo, deleted *model.Pipeline) (bool, error) {
	_store, ok := store.TryFromContext(ctx)
	if !ok {
		return false, errors.New("could not get store from context")
	}

	repo, err := _store.GetRepoNameFallback(c.id, tmpRepo.ForgeRemoteID, tmpRepo.FullName)
	if err != nil {
		return false, err
	}

	user, err := _store.GetUser(repo.UserID)
	if err != nil {
		return false, err
	}

	forge.Refresh(ctx, c, _store, user)

	gh, err := c.newClientToken(ctx, user.AccessToken)
	if err != nil {
		return false, err
	}

	base := baseBranchOfDeletedBranch(tmpRepo, deleted.Branch)
	comparison, _, err := gh.Repositories.CompareCommits(ctx, repo.Owner, repo.Name, base, deleted.Commit, &github.ListOptions{PerPage: 1})
	if err != nil {
		return false, err
	}

	return comparison.GetAheadBy() == 0, nil
}
