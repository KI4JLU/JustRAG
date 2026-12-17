import { describe, expect, it } from 'vitest';
import { hasCode } from './codeLines';

// Oracle: what a reader calls the text. Prose taken for code is sent to the model as code, which
// then translates only comments and strings, so it would come back untranslated.
describe('hasCode', () => {
  it.each([
    'Alle Mitarbeiter(innen) sind herzlich zur Feier eingeladen.',
    'Liebe Kolleg(inn)en,\n\ndie Student(inn)en werden gebeten, sich anzumelden.\n\nViele Grüße',
    'Liebe Mitarbeiter(innen)',
    'Sehr geehrte(r) Frau/Herr Muster, vielen Dank für Ihre Nachricht.',
    'Please attach the file(s).',
    'Einzureichen sind:\n- ein Lebenslauf;\n- ein Anschreiben;\n- Zeugnisse;\n- eine Arbeitsprobe.',
    'Einzureichen sind:\n- Lebenslauf (tabellarisch);\n- Zeugnisse (Abitur, Bachelor);\n- Nachweis(e).',
    'Die Zulassung wird versagt, wenn\n1. die Unterlagen unvollständig sind;\n2. die Frist versäumt wurde;\n3. die Prüfung endgültig nicht bestanden ist.',
    'Die Verarbeitung erfolgt nach Art. 6(1)(f) DSGVO.',
    'if you have questions (or comments), please let me know.',
    'Students can apply online\nfor the winter term and will\nreturn the form by post\nif they cannot attend.',
    'Die Funktion getUser() liefert den aktuellen Benutzer.',
    'Hello friend\nif you could help me.',
  ])('reads %j as prose', (text) => {
    expect(hasCode(text)).toBe(false);
  });

  it.each([
    'def greet(name):\n    """Sagt Hallo."""\n    print(f"Hallo {name}")\n',
    'def speichern(pfad):\n    if not pfad:\n        raise ValueError("Bitte geben Sie einen gültigen Pfad an.")\n    return True',
    'const x = 1;\nconsole.log("Hallo Welt");\n',
    'const a = b + c;\nfunction f(x) { return x * 2; }',
    'const error = "Die Datei konnte nicht gespeichert werden.";',
    'showToast("Die Datei konnte nicht gespeichert werden.", error, retry);',
    'package main\n\nfunc main() {\n\tfmt.Println("Hallo")\n}\n',
    'public class Main {\n  public static void main(String[] args) {\n    System.out.println("Hallo Welt, wie geht es dir?");\n  }\n}',
    '#include <stdio.h>\nint main(void) {\n  printf("Hallo");\n  return 0;\n}',
    'SELECT id, name, email FROM users WHERE id = 3;',
    'body {\n  color: red;\n  margin: 0;\n  padding: 0;\n  font-size: 12px;\n  line-height: 1.5;\n  display: block;\n}',
    'if (user && user.active) {\n  // Nur angemeldete Personen sehen den Bereich\n  render(user);\n}',
    'fn main() {\n    let mut x = 5;\n    println!("Hallo {}", x);\n}',
  ])('reads %j as code', (text) => {
    expect(hasCode(text)).toBe(true);
  });
});
