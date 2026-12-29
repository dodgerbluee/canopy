/** "1 photo", "3 photos". */
export function counted(n: number, one: string, many = one + 's'): string {
  return `${n} ${n === 1 ? one : many}`;
}
