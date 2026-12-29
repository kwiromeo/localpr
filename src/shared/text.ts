/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

/** `quote` on one line, with the middle cut out if it's over `max`
 *  characters. It cuts between code points, so it can't split an emoji. */
export function shortQuote(quote: string, max: number): string {
  const chars = [...quote.replace(/\s+/g, ' ').trim()]
  if (chars.length <= max) return chars.join('')
  const half = (max - 3) / 2
  const head = chars.slice(0, Math.ceil(half)).join('').trimEnd()
  const tail = chars.slice(-Math.floor(half)).join('').trimStart()
  return `${head} … ${tail}`
}
