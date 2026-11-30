// Package auth manages local users, their roles and their sessions.
//
// Passwords are stored as argon2id hashes. Sessions are random 256-bit
// tokens kept in an httpOnly cookie; the database stores only their SHA-256.
// Every session carries a CSRF token that clients echo in the X-CSRF-Token
// header of state-changing requests.
package auth

import "fmt"

// Role is a user's role. Each role can do everything the roles below it
// can.
type Role string

const (
	// RoleViewer sees live values, trends, alarms and logs.
	RoleViewer Role = "viewer"
	// RoleOperator also acknowledges and shelves alarms and operates
	// sectors and relays.
	RoleOperator Role = "operator"
	// RoleMaintenance also changes setpoints and relay modes.
	RoleMaintenance Role = "maintenance"
	// RoleAdmin also manages users.
	RoleAdmin Role = "admin"
)

var roleLevel = map[Role]int{RoleViewer: 1, RoleOperator: 2, RoleMaintenance: 3, RoleAdmin: 4}

// Roles lists the roles from lowest to highest.
var Roles = []Role{RoleViewer, RoleOperator, RoleMaintenance, RoleAdmin}

// ParseRole checks a role name.
func ParseRole(s string) (Role, error) {
	r := Role(s)
	if _, ok := roleLevel[r]; !ok {
		return "", fmt.Errorf("role %q is unknown; use viewer, operator, maintenance or admin", s)
	}
	return r, nil
}

// AtLeast reports whether r includes the rights of min.
func (r Role) AtLeast(min Role) bool { return roleLevel[r] >= roleLevel[min] && roleLevel[min] > 0 }
