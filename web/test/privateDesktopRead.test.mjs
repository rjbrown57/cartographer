import test from 'node:test';
import { exercisePrivateReads } from './privateReadFixture.mjs';
test('desktop requires login before data and clears it on logout or revocation', async () => {
    await exercisePrivateReads('desktop', () => import('../js/react/desktop.js'));
});
