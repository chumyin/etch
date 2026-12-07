package windows

import (
	"errors"
	"slices"
	"sync"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// JumpListController controls the app's jump list on Windows.
type JumpListController struct {
	mu    sync.Mutex
	tasks []JumpListTask
}

// JumpList manages the Windows taskbar jump list tasks.
var JumpList = &JumpListController{}

// Supported reports whether Windows taskbar jump lists are supported in this session.
func (j *JumpListController) Supported() bool {
	host.NeedsApp("JumpList.Supported")
	return host.OnMainValue(func() bool {
		if cb, ok := host.Backend().(driver.CapabilityBackend); ok {
			return cb.Capabilities()&driver.CapJumpList != 0
		}
		return true
	})
}

// JumpListTask is an entry in the Tasks category of the Windows jump list.
type JumpListTask struct {
	Title       string
	Description string
	Path        string
	Args        []string
	WorkingDir  string
	IconPath    string
	IconIndex   int
}

// SetTasks sets the Tasks category of the Windows jump list.
func (j *JumpListController) SetTasks(tasks []JumpListTask) error {
	host.NeedsApp("JumpList.SetTasks")
	for _, t := range tasks {
		if t.Title == "" {
			return errors.New("etch: JumpList.SetTasks: every task needs a title")
		}
	}
	tasks = slices.Clone(tasks)
	for i := range tasks {
		tasks[i].Args = slices.Clone(tasks[i].Args)
	}
	return host.OnMainValue(func() error {
		j.mu.Lock()
		old := j.tasks
		j.tasks = tasks
		list := j.snapshot()
		j.mu.Unlock()
		err := host.Backend().App().SetJumpList(list)
		if err != nil {
			j.mu.Lock()
			j.tasks = old
			j.mu.Unlock()
		}
		return err
	})
}

// Tasks returns the tasks currently set with SetTasks.
func (j *JumpListController) Tasks() []JumpListTask {
	j.mu.Lock()
	defer j.mu.Unlock()
	tasks := slices.Clone(j.tasks)
	for i := range tasks {
		tasks[i].Args = slices.Clone(tasks[i].Args)
	}
	return tasks
}

func (j *JumpListController) snapshot() driver.JumpList {
	var list driver.JumpList
	for _, t := range j.tasks {
		list.Tasks = append(list.Tasks, driver.JumpListTask{
			Title:       t.Title,
			Description: t.Description,
			Path:        t.Path,
			Args:        slices.Clone(t.Args),
			WorkingDir:  t.WorkingDir,
			IconPath:    t.IconPath,
			IconIndex:   t.IconIndex,
		})
	}
	return list
}
