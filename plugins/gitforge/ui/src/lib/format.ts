import { format, formatDistanceToNowStrict, isThisYear } from 'date-fns'

export function relativeTime(date: Date): string {
  return formatDistanceToNowStrict(date, { addSuffix: true })
}

export function whenTimestamp(date: Date): string {
  return format(date, isThisYear(date) ? 'MM-dd HH:mm' : 'yyyy-MM-dd')
}

export function fullTimestamp(date: Date): string {
  return format(date, 'MMM d, yyyy · HH:mm')
}
