import { statusColor } from './split-status-view';

describe('statusColor', () => {
  it('shows terminal server-owned states as successful', () => {
    expect(statusColor('settled')).toBe('success');
    expect(statusColor('applied')).toBe('success');
  });

  it('shows unfinished and attention states as warnings', () => {
    expect(statusColor('pending')).toBe('warning');
    expect(statusColor('attention')).toBe('warning');
  });
});
