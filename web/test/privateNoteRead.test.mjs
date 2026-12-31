import test from 'node:test';
import { exercisePrivateReads } from './privateReadFixture.mjs';
test('note requires login before data and clears it on logout or revocation', async () => {
    await exercisePrivateReads('note', () => import('../js/react/note.js'));
});
