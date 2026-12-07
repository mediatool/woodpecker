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

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// cancelPipelinesOfDeletedBranch answers the webhook like pipeline creation
// does: it waits up to WebhookSyncTimeout and lets a slower cancel finish in
// the background.
func cancelPipelinesOfDeletedBranch(c *gin.Context, _forge forge.Forge, _store store.Store, repo *model.Repo, user *model.User, deleted *model.Pipeline) {
	bgCtx, cancel := context.WithTimeout(context.Background(), backgroundPipelineCreationTimeout)

	done := make(chan error, 1)
	go func() {
		defer cancel()
		err := pipeline.CancelForDeletedBranch(bgCtx, _forge, _store, repo, user, deleted.Branch, deleted.Commit)
		if err != nil {
			log.Error().Err(err).Str("repo", repo.FullName).Str("branch", deleted.Branch).Msg("could not cancel pipelines of deleted branch")
		}
		done <- err
	}()

	var timeout <-chan time.Time
	if syncTimeout := server.Config.Server.WebhookSyncTimeout; syncTimeout > 0 {
		timeout = time.After(syncTimeout)
	}

	select {
	case err := <-done:
		if err != nil {
			c.String(http.StatusInternalServerError, err.Error())
			return
		}
		c.Status(http.StatusNoContent)
	case <-timeout:
		c.Status(http.StatusAccepted)
	}
}
