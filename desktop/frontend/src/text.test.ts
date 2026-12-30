import { expect, test } from 'vitest';

import { inOrder } from './text';

test('input is written in order, even if a call is slow or fails', async () => {
  const written: string[] = [];
  const calls: (() => void)[] = [];
  const input = inOrder((data) => {
    written.push(data);
    return new Promise((resolve, reject) => calls.push(calls.length ? resolve : () => reject(new Error('slow'))));
  });
  input('a');
  input('b');
  input('\r');
  expect(written).toEqual(['a']);
  calls[0]!();
  await new Promise((r) => setTimeout(r));
  expect(written).toEqual(['a', 'b\r']);
  calls[1]!();
  await new Promise((r) => setTimeout(r));
  input('c');
  expect(written).toEqual(['a', 'b\r', 'c']);
});
