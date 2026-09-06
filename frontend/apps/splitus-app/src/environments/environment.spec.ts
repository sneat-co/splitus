import { splitusExternalOriginsForHostname } from './environment';

describe('splitusExternalOriginsForHostname', () => {
  it.each(['localhost', '127.0.0.1', 'splitus.localhost'])(
    'uses the local Debtus app for %s',
    (hostname) => {
      expect(splitusExternalOriginsForHostname(hostname).debtus).toBe(
        'http://localhost:4211',
      );
    },
  );

  it('uses the deployed Debtus app outside the local stack', () => {
    expect(splitusExternalOriginsForHostname('splitus.app').debtus).toBe(
      'https://debtus.app',
    );
  });
});
