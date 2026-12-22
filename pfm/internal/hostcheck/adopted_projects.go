package hostcheck

import (
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/installer"
)

const checkAdoptedProjects = "adopted-projects"

// adoptedProjectsRule warns when the rule listing this host's adopted projects is
// not what pfm install would write; a list that could not be computed, wholly
// or in part, is a SKIPPED row naming why, never "in sync".
func adoptedProjectsRule(env Env) ([]Row, error) {
	plan, err := installer.PlanAdoptedProjects(env.Home, env.Store, env.AdoptedProjects)
	if err != nil {
		return []Row{{
			Skipped, checkAdoptedProjects, installer.AdoptedProjectsRulePath(env.Store),
			"not checked: " + err.Error(), "make it readable, then rerun pfm doctor",
		}}, nil
	}
	if plan.State == "" && plan.Partial != nil {
		return []Row{{
			Skipped, checkAdoptedProjects, plan.Path, "in sync where checked; not checked: " + plan.Partial.Error(),
			"make it readable, then rerun pfm doctor",
		}}, nil
	}
	if plan.State == "" {
		return nil, nil
	}
	return []Row{
		{
			Warn,
			checkAdoptedProjects,
			plan.Path,
			fmt.Sprintf(
				"%s: the adopted-projects list differs from this host's %d project(s)",
				plan.State,
				len(plan.Projects),
			),
			"pfm install --yes",
		},
	}, nil
}
