package chatmemory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

const (
	// sliceWeight is all chats' share of the processor beside the user's services, which weigh 100 each.
	sliceWeight   = 1000
	defaultWeight = 100 // the kernel's own
)

// weighSlice gives all chats together their share of the processor.
func (keeper *Keeper) weighSlice(ctx context.Context, used bool) {
	if !used || keeper.noWeight {
		return
	}
	weight, err := keeper.Groups.CPUWeight(sliceGroup(keeper.UID))
	if err == nil && weight == sliceWeight {
		return
	}
	// Without the kernel's own answer the weight is set once and believed.
	keeper.noWeight = errors.Is(err, fs.ErrNotExist)
	if err != nil && !keeper.noWeight {
		keeper.fault(err)
		return
	}
	keeper.fault(setSliceWeight(ctx, keeper.Runner, sliceWeight))
}

// unweighSlice gives the slice its default weight back where it still has the chats' one.
func unweighSlice(ctx context.Context, runner servicemanager.Runner, groups gather.Cgroups, uid int) error {
	weight, err := groups.CPUWeight(sliceGroup(uid))
	// shortcut: no weight to read means none is in force, and one set blindly stays; reset it blindly too if a
	// host ever delegates the cpu controller later.
	if errors.Is(err, fs.ErrNotExist) || err == nil && weight != sliceWeight {
		return nil
	}
	if err != nil {
		return err
	}
	return setSliceWeight(ctx, runner, defaultWeight)
}

func setSliceWeight(ctx context.Context, runner servicemanager.Runner, weight uint64) error {
	property := servicemanager.NumberProperty("CPUWeight", weight)
	if err := servicemanager.SetUnitProperties(ctx, runner, slice, property).Err(); err != nil {
		return fmt.Errorf("weigh %s: %w", slice, err)
	}
	return nil
}
