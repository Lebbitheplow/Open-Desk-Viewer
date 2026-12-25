import type { User } from '../lib/api';
import { formatDate } from '../lib/format';
import { AccountControls } from './AccountControls';

const button =
  'rounded-md border border-gray-300 px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50';

interface UserRowProps {
  user: User;
  /** The roles the caller may grant. */
  roles: string[];
  canManage: boolean;
  opened: boolean;
  onToggle: () => void;
  onGrant: (role: string) => void;
  onRevoke: (role: string) => void;
  onSetActive: (active: boolean) => void;
  onRemove: () => void;
  onTemporaryPassword: (password: string) => void;
}

/** One user, and the account controls that open beneath them. */
export function UserRow({ user, roles, canManage, opened, ...on }: UserRowProps) {
  return (
    <>
      <tr>
        <td className="px-4 py-2 font-medium text-gray-900">{user.display_name}</td>
        <td className="px-4 py-2 text-gray-700">{user.email}</td>
        <td className="px-4 py-2">
          <div className="flex flex-wrap items-center gap-1">
            {user.roles.map((role) =>
              canManage ? (
                <button
                  key={role}
                  type="button"
                  title={`Revoke ${role}`}
                  onClick={() => on.onRevoke(role)}
                  className="rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-700 hover:bg-red-100 hover:text-red-700"
                >
                  {role} ×
                </button>
              ) : (
                <span key={role} className="rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-700">
                  {role}
                </span>
              ),
            )}
            {canManage && (
              <select
                aria-label={`Grant a role to ${user.display_name}`}
                value=""
                onChange={(event) => {
                  if (event.target.value) on.onGrant(event.target.value);
                }}
                className="rounded-md border border-gray-300 px-1 py-0.5 text-xs"
              >
                <option value="">+</option>
                {roles
                  .filter((role) => !user.roles.includes(role))
                  .map((role) => (
                    <option key={role} value={role}>
                      {role}
                    </option>
                  ))}
              </select>
            )}
          </div>
        </td>
        <td className="px-4 py-2 text-gray-500">{formatDate(user.last_login)}</td>
        <td className="px-4 py-2">
          <span
            className={`rounded-full px-2 py-0.5 text-xs font-medium ${
              user.active ? 'bg-green-100 text-green-800' : 'bg-red-100 text-red-800'
            }`}
          >
            {user.active ? 'Active' : 'Disabled'}
          </span>
        </td>
        <td className="px-4 py-2">
          <div className="flex items-center gap-2">
            <button type="button" aria-expanded={opened} onClick={on.onToggle} className={button}>
              Account
            </button>
            {canManage && (
              <>
                <button type="button" onClick={() => on.onSetActive(!user.active)} className={button}>
                  {user.active ? 'Deactivate' : 'Activate'}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    if (
                      window.confirm(
                        `Remove ${user.email}? This deletes their sign-in account as well as their portal user, and rotates the connection password of every device they could reach. The record of what they did is kept.`,
                      )
                    ) {
                      on.onRemove();
                    }
                  }}
                  className="rounded-md border border-gray-300 px-2.5 py-1 text-xs font-medium text-red-700 hover:bg-red-50"
                >
                  Remove
                </button>
              </>
            )}
          </div>
        </td>
      </tr>
      {opened && (
        <tr>
          <td colSpan={6} className="bg-gray-50 px-4 py-4">
            <AccountControls
              user={user}
              canManage={canManage}
              onTemporaryPassword={on.onTemporaryPassword}
            />
          </td>
        </tr>
      )}
    </>
  );
}
