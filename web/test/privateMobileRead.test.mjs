import test from 'node:test';
import { exercisePrivateReads } from './privateReadFixture.mjs';
test('mobile requires login before data and clears it on logout or revocation', async () => {
    await exercisePrivateReads('mobile', () => import('../js/react/mobile.js'));
});
