package jobs

import (
	"encoding/json"

	"github.com/hibiken/asynq"
)

type PluginSyncPayload struct {
	ID      string `json:"id"`
	Trigger string `json:"trigger"`
	Version string `json:"version,omitempty"`
}

func NewPluginSyncTask(id, trigger, version string) *asynq.Task {
	body, _ := json.Marshal(PluginSyncPayload{id, trigger, version})
	return asynq.NewTask(TypePluginSync, body)
}
