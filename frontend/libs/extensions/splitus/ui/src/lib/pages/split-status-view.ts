/** Badge color for server-owned posting and settlement states. */
export function statusColor(status: string): 'success' | 'warning' {
  return status === 'settled' || status === 'applied' ? 'success' : 'warning';
}
