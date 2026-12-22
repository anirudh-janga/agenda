package launch

import (
	"errors"
	"fmt"

	"github.com/anirudh-janga/agenda/internal/core"
)

// Kind is a level of the plan tree.
type Kind string

const (
	Plan  Kind = "plan"
	Wave  Kind = "wave"
	Story Kind = "story"
	Task  Kind = "task"
)

// Target is the work for one agent: a story, or a single task of it. Targets
// come from Targets.
type Target struct {
	storyID int64
	taskID  int64 // 0 for the whole story
}

// Targets lists what to start for one row of the tree. A plan or a wave gives
// every story that is ready, a story itself, and a task only that task.
func Targets(plans []*core.Plan, kind Kind, id int64) ([]Target, error) {
	for _, p := range plans {
		if kind == Plan && p.ID == id {
			return ready(p)
		}
		for _, w := range p.Waves {
			if kind == Wave && w.ID == id {
				if state := p.State(w); state != core.WaveOpen {
					return nil, fmt.Errorf("this wave is %s, so nothing in it can be started", state)
				}
				return ready(p)
			}
			for _, st := range w.Stories {
				if kind == Story && st.ID == id {
					return []Target{{storyID: id}}, nil
				}
				for _, t := range st.Tasks {
					if kind != Task || t.ID != id {
						continue
					}
					if t.Status == core.TaskDone || t.Status == core.TaskSkipped {
						return nil, fmt.Errorf("task %d is already %s", id, t.Status)
					}
					return []Target{{storyID: st.ID, taskID: id}}, nil
				}
			}
		}
	}
	return nil, fmt.Errorf("there is no %s with ID %d", kind, id)
}

// ready lists the stories of the plan's open wave that nobody has started.
func ready(p *core.Plan) ([]Target, error) {
	if p.Status != core.PlanActive {
		return nil, fmt.Errorf("the plan is %s; it must be active before agents can start", p.Status)
	}
	var list []Target
	for _, st := range p.ReadyStories() {
		list = append(list, Target{storyID: st.ID})
	}
	if len(list) == 0 {
		return nil, errors.New("no story here is ready to start: each one is taken, blocked or finished")
	}
	return list, nil
}
