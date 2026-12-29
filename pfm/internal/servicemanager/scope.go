package servicemanager

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// UserManagerGroup is the control group systemd runs uid's user manager in, every unit of it below.
func UserManagerGroup(uid int) string {
	id := strconv.Itoa(uid)
	return "/user.slice/user-" + id + ".slice/user@" + id + ".service"
}

// Property is one unit property as busctl takes it: its name, its D-Bus signature and its values.
type Property []string

// NumberProperty is an unsigned 64-bit property.
func NumberProperty(name string, value uint64) Property {
	return Property{name, "t", strconv.FormatUint(value, 10)}
}

// TextProperty is a string property.
func TextProperty(name, value string) Property { return Property{name, "s", value} }

// The systemd manager's D-Bus address.
const (
	managerName      = "org.freedesktop.systemd1"
	managerObject    = "/org/freedesktop/systemd1"
	managerInterface = managerName + ".Manager"
)

func callUserManager(ctx context.Context, runner Runner, method, signature string, arguments ...string) Answer {
	return answerOf(ctx, runner, append([]string{
		BusctlBinary, userFlag, "call", managerName, managerObject, managerInterface, method, signature,
	}, arguments...))
}

func propertyArguments(properties []Property) []string {
	arguments := []string{strconv.Itoa(len(properties))}
	for _, property := range properties {
		arguments = append(arguments, property...)
	}
	return arguments
}

func pidArguments(pids []int) []string {
	arguments := []string{strconv.Itoa(len(pids))}
	for _, pid := range pids {
		arguments = append(arguments, strconv.Itoa(pid))
	}
	return arguments
}

// StartScope asks the user manager to make the scope unit and move pids into it. It is Delegate, without
// which AttachToScope is refused later. The answer comes before the move is done.
func StartScope(ctx context.Context, runner Runner, unit string, pids []int, properties ...Property) Answer {
	all := append([]Property{
		{"Delegate", "b", "true"},
		append(Property{"PIDs", "au"}, pidArguments(pids)...),
	}, properties...)
	arguments := append([]string{unit, "fail"}, propertyArguments(all)...)
	return callUserManager(ctx, runner, "StartTransientUnit", "ssa(sv)a(sa(sv))", append(arguments, "0")...)
}

// AttachToScope moves pids into a running Delegate scope: into its group below, "/{name}", or "" for the scope
// itself, which the kernel refuses once the scope's groups have limits of their own.
func AttachToScope(ctx context.Context, runner Runner, unit, below string, pids []int) Answer {
	return callUserManager(ctx, runner, "AttachProcessesToUnit", "ssau",
		append([]string{unit, below}, pidArguments(pids)...)...)
}

// SetUnitProperties changes a unit until the user manager ends.
func SetUnitProperties(ctx context.Context, runner Runner, unit string, properties ...Property) Answer {
	return callUserManager(ctx, runner, "SetUnitProperties", "sba(sv)",
		append([]string{unit, "true"}, propertyArguments(properties)...)...)
}

// Lingers reports whether uid's user manager outlives the user's last logout.
func Lingers(ctx context.Context, runner Runner, uid int) (bool, error) {
	answer := answerOf(ctx, runner, []string{
		LoginctlBinary, "show-user", strconv.Itoa(uid), "--property=Linger", "--value",
	})
	if err := answer.Err(); err != nil {
		return false, fmt.Errorf("%s: %w", answer.Command(), err)
	}
	switch text := strings.TrimSpace(string(answer.Result.Stdout)); text {
	case "yes":
		return true, nil
	case "no":
		return false, nil
	default:
		return false, fmt.Errorf("%s answered %q, neither yes nor no", answer.Command(), text)
	}
}
