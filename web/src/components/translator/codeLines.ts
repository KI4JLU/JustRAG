/*
 * Whether a text is program code, told line by line from its shape. Prose shares signs with code:
 * optional endings („Mitarbeiter(innen)", "file(s)"), list items and clauses that end in a
 * semicolon, and English sentences that start with `if` or `for`. So a line that reads as a
 * sentence is never code, and a semicolon or a bracket alone does not make one.
 */

/** Optional endings in brackets: „Student(inn)en", „geehrte(r)", "student(s)". */
const OPTIONAL_ENDING = /(\p{L}{2})\((?:inn(?:en)?|in|ies|se|e[nmrs]?|[mnrs])\)/gu;
/** What a line says to people: strings and trailing comments. Their words do not make the line prose. */
const QUOTED = /"(?:[^"\\]|\\.)*"|`(?:[^`\\]|\\.)*`|(?<!\p{L})'(?:[^'\\]|\\.)*'|(?:^|\s)(?:\/\/|#\s).*$|\/\*.*?\*\//gu;

/** A line that opens or closes a block, or an SQL statement: code whatever its words. */
const BLOCK_OR_SQL = /[{}]\s*[;,)]*\s*$|^\s*(?:SELECT\s|INSERT\s+INTO\s|DELETE\s+FROM\s|UPDATE\s+\S+\s+SET\s)/;
const OPERATOR = /=>|[=!]==?|:=|\+=|&&|\|\|/;
const CALL = /[A-Za-z_$][\w$]*\(/;
const KEYWORD_START =
  /^\s*(?:import|export|const|let|var|def|class|return|if|for|while|function|func|fn|package|public|private|#include|using)\b/;
const CODE_PUNCTUATION = /[;{}()=[\]<>:$#]/;
/** A statement's end: the semicolon after something only code writes, or a CSS declaration. */
const STATEMENT = /[=[\]{}<>].*;\s*$|^\s*[a-z-]+\s*:\s*\S.*;\s*$/;

/** Words code is made of: they do not count as words of a sentence. */
const CODE_WORDS = new Set(
  ('import export default from as const let var def class return if elif else for while do in of is not and or function func fn ' +
    'package public private protected static final abstract readonly async await new delete using namespace void int long short ' +
    'char float double bool boolean string unsigned signed struct enum interface type extends implements throws throw raise try ' +
    'catch except finally with lambda yield true false null none nil this self echo print').split(' '),
);
const WORD = /^\p{L}[\p{L}'’-]*$/u;
/** Words in a row that make a line a sentence. */
const SENTENCE_WORDS = 3;

/** Whether a line holds a run of plain words, as a sentence does. */
function readsAsSentence(line: string): boolean {
  let run = 0;
  for (const raw of line.replace(QUOTED, ' " ').split(/\s+/)) {
    const token = raw.replace(/^[("'„“»«‚‘[]+|[)"'“”»«‘’\].:;!?,]+$/gu, '');
    if (!WORD.test(token)) {
      run = 0;
      continue;
    }
    // A keyword neither counts nor ends the run: prose has "and", "for" and "is" too.
    if (!CODE_WORDS.has(token.toLowerCase())) run += 1;
    if (run >= SENTENCE_WORDS) return true;
    // A comma ends it: the arguments of a call are no sentence.
    if (/,$/.test(raw)) run = 0;
  }
  return false;
}

/** Whether a line is code. */
export function isCodeLine(text: string): boolean {
  const line = text.replace(OPTIONAL_ENDING, '$1');
  if (BLOCK_OR_SQL.test(line)) return true;
  const signs =
    OPERATOR.test(line) || CALL.test(line) || STATEMENT.test(line) || (KEYWORD_START.test(line) && CODE_PUNCTUATION.test(line));
  return signs && !readsAsSentence(line);
}

/** Whether enough of the text's lines are code. */
export function hasCode(text: string): boolean {
  const lines = text.split('\n').filter((line) => line.trim());
  if (lines.length === 0) return false;
  if (lines.length === 1) return isCodeLine(lines[0]!) && /[;{}()=]/.test(lines[0]!);
  return lines.filter(isCodeLine).length / lines.length >= 0.3;
}
