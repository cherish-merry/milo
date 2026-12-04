// Ported from Orca (https://github.com/stablyai/orca), MIT License, Copyright (c) 2026 Lovecast Inc.
// See ./ORCA-LICENSE.txt. Source: src/renderer/src/components/editor/csv/document/csv-parse.ts
// and csv-delimiter-detection.ts; Orca's CsvPreviewError is replaced by a plain Error carrying the same code.

class CsvPreviewError extends Error { constructor(readonly code: string) { super(code) } }


export type CsvParseResult = { rows: string[][]; maxColumns: number }
export type CsvParseLimits = {
  maxCells?: number
  maxColumns?: number
  maxRecordLength?: number
  stripBom?: boolean
  retainRows?: boolean
  onField?: (start: number, end: number) => void
  onRecord?: (start: number, contentEnd: number, end: number) => void
}

export function parseCsv(
  source: string,
  delimiter = ',',
  limits: CsvParseLimits = {}
): CsvParseResult {
  const rows: string[][] = []
  let row: string[] = []
  let start = limits.stripBom !== false && source.charCodeAt(0) === 0xfeff ? 1 : 0
  let recordStart = start
  let fieldStart = start
  let parts: string[] = []
  let fieldLength = 0
  let inQuotes = false
  let hasContent = false
  let maxColumns = 0
  let cells = 0
  const appendSpan = (end: number): void => {
    if (end > start) {
      parts.push(source.slice(start, end))
      fieldLength += end - start
    }
  }
  const pushField = (end: number): void => {
    if (row.length >= (limits.maxColumns ?? Infinity) || ++cells > (limits.maxCells ?? Infinity)) {
      throw new CsvPreviewError('too-many-cells')
    }
    // Slice ordinary fields once; only escaped or interleaved quotes need a join.
    if (parts.length) {
      appendSpan(end)
      row.push(parts.join(''))
    } else {
      row.push(source.slice(start, end))
    }
    limits.onField?.(fieldStart, end)
    parts = []
    fieldLength = 0
    start = end + 1
    fieldStart = start
  }
  const pushRow = (end: number, next: number): void => {
    if (end - recordStart > (limits.maxRecordLength ?? Infinity)) {
      throw new CsvPreviewError('record-too-large')
    }
    pushField(end)
    maxColumns = Math.max(maxColumns, row.length)
    if (limits.retainRows !== false) {
      rows.push(row)
    }
    limits.onRecord?.(recordStart, end, next)
    row = []
    hasContent = false
    start = next
    recordStart = next
    fieldStart = next
  }
  for (let i = start; i < source.length; i += 1) {
    const ch = source[i]
    if (
      i - recordStart >= (limits.maxRecordLength ?? Infinity) &&
      (inQuotes || (ch !== '\r' && ch !== '\n'))
    ) {
      throw new CsvPreviewError('record-too-large')
    }
    if (inQuotes) {
      if (ch === '"') {
        appendSpan(i)
        if (source[i + 1] === '"') {
          parts.push('"')
          fieldLength += 1
          i += 1
        } else {
          inQuotes = false
        }
        start = i + 1
      }
      continue
    }
    if (ch === '"' && fieldLength + i - start === 0) {
      inQuotes = true
      hasContent = true
      start = i + 1
    } else if (ch === delimiter) {
      pushField(i)
      hasContent = true
    } else if (ch === '\r' || ch === '\n') {
      const end = i
      if (ch === '\r' && source[i + 1] === '\n') {
        i += 1
      }
      pushRow(end, i + 1)
    } else {
      hasContent = true
    }
  }
  if (hasContent || row.length) {
    pushRow(source.length, source.length)
  }
  return { rows, maxColumns }
}

export const CSV_DELIMITER_SNIFF_SCAN_CODE_UNITS = 64 * 1024

const LINE_FEED_CODE_UNIT = 10
const CARRIAGE_RETURN_CODE_UNIT = 13

export function detectCsvDelimiter(filePath: string, content: string): string {
  if (filePath.toLowerCase().endsWith('.tsv')) {
    return '\t'
  }
  // Strip the UTF-8 BOM before sniffing so it cannot affect first-cell classification.
  let text = content
  if (text.charCodeAt(0) === 0xfeff) {
    text = text.slice(1)
  }
  // Skip blank leading lines and keep quoted header cells within the first logical record.
  const firstRecord = findFirstNonEmptyCsvSniffRecord(text)
  const tabs = countDelimiterOutsideQuotes(firstRecord, '\t')
  const semicolons = countDelimiterOutsideQuotes(firstRecord, ';')
  const commas = countDelimiterOutsideQuotes(firstRecord, ',')
  // Keep the existing comma/tab choice unless semicolon strictly wins.
  const existingDelimiter = tabs > commas ? '\t' : ','
  if (semicolons > commas && semicolons > tabs) {
    return hasConsistentExistingCsvColumns(text, existingDelimiter) ? existingDelimiter : ';'
  }
  return existingDelimiter
}

// Header punctuation should not replace an otherwise consistent comma/tab table.
function hasConsistentExistingCsvColumns(text: string, delimiter: string): boolean {
  const scanLength = Math.min(text.length, CSV_DELIMITER_SNIFF_SCAN_CODE_UNITS)
  const records: { delimiters: number; semicolons: number }[] = []
  let delimiters = 0
  let semicolons = 0
  let inQuotes = false
  let fieldIsEmpty = true
  let hasContent = false
  const pushRecord = (): void => {
    if (hasContent) {
      records.push({ delimiters, semicolons })
    }
    delimiters = 0
    semicolons = 0
    fieldIsEmpty = true
    hasContent = false
  }

  for (let index = 0; index < scanLength && records.length < 8; index += 1) {
    const ch = text[index]
    if (inQuotes) {
      if (ch === '"') {
        if (text[index + 1] === '"' && index + 1 < scanLength) {
          fieldIsEmpty = false
          index += 1
        } else {
          inQuotes = false
        }
      } else {
        fieldIsEmpty = false
      }
      continue
    }
    if (ch === '"' && fieldIsEmpty) {
      inQuotes = true
      hasContent = true
      continue
    }
    if (ch === '\r' || ch === '\n') {
      pushRecord()
      if (ch === '\r' && text[index + 1] === '\n') {
        index += 1
      }
      continue
    }
    if (ch === delimiter) {
      delimiters += 1
      fieldIsEmpty = true
    } else {
      fieldIsEmpty = false
    }
    if (ch === ';') {
      semicolons += 1
    }
    hasContent ||= !isCsvSniffWhitespace(text.charCodeAt(index))
  }
  if (scanLength === text.length && records.length < 8 && !inQuotes) {
    pushRecord()
  }
  const first = records[0]
  return Boolean(
    first &&
    first.delimiters > 0 &&
    records.length > 1 &&
    records.every((record) => record.delimiters === first.delimiters) &&
    records.some((record) => record.semicolons !== first.semicolons)
  )
}

function findFirstNonEmptyCsvSniffRecord(text: string): string {
  // Scan a representative record without allocating an array entry per pasted/dropped row.
  const scanLength = Math.min(text.length, CSV_DELIMITER_SNIFF_SCAN_CODE_UNITS)
  let recordStart = 0
  let recordHasContent = false
  let inQuotes = false
  let fieldIsEmpty = true
  let quoteStartedAtFieldStart = false

  for (let index = 0; index < scanLength; index += 1) {
    const codeUnit = text.charCodeAt(index)
    if (
      (codeUnit === LINE_FEED_CODE_UNIT || codeUnit === CARRIAGE_RETURN_CODE_UNIT) &&
      !(inQuotes && quoteStartedAtFieldStart)
    ) {
      if (recordHasContent) {
        return text.slice(recordStart, index)
      }
      if (
        codeUnit === CARRIAGE_RETURN_CODE_UNIT &&
        index + 1 < scanLength &&
        text.charCodeAt(index + 1) === LINE_FEED_CODE_UNIT
      ) {
        index += 1
      }
      recordStart = index + 1
      fieldIsEmpty = true
      continue
    }
    // Mid-cell quotes shield delimiters, but only field-leading quotes extend the record.
    if (codeUnit === 0x22) {
      if (inQuotes && index + 1 < scanLength && text.charCodeAt(index + 1) === 0x22) {
        index += 1
      } else {
        if (!inQuotes) {
          quoteStartedAtFieldStart = fieldIsEmpty
        }
        inQuotes = !inQuotes
      }
      fieldIsEmpty = false
    } else if (!inQuotes) {
      fieldIsEmpty = codeUnit === 0x2c || codeUnit === 0x3b || codeUnit === 0x09
    }
    if (!recordHasContent && !isCsvSniffWhitespace(codeUnit)) {
      recordHasContent = true
    }
  }

  return recordHasContent ? text.slice(recordStart, scanLength) : ''
}

function isCsvSniffWhitespace(codeUnit: number): boolean {
  return (
    codeUnit === 0x09 ||
    codeUnit === 0x0b ||
    codeUnit === 0x0c ||
    codeUnit === 0x20 ||
    codeUnit === 0xa0
  )
}

function countDelimiterOutsideQuotes(line: string, delimiter: string): number {
  let count = 0
  let inQuotes = false
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i]
    if (ch === '"') {
      if (inQuotes && line[i + 1] === '"') {
        i += 1
      } else {
        inQuotes = !inQuotes
      }
      continue
    }
    if (!inQuotes && ch === delimiter) {
      count += 1
    }
  }
  return count
}
