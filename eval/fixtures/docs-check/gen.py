#!/usr/bin/env python3
"""Synthetic account statements for the document-check eval.

Deterministic (seed 20261214). Writes statements/stmt_NN.pdf, rules/rules_booking.md
and cases.jsonl next to this file. `--verify` recomputes every expected value from
the row data and compares it with cases.jsonl on disk (exit 0 = consistent).
Amounts are integer cents; German format 1.234,56 and dd.mm.yyyy in the PDFs.
"""
import datetime as dt
import json
import os
import random
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
SEED = 20261214
ROW_COUNTS = [15, 20, 30, 40, 50, 60, 80, 100, 110, 120]
PERIOD_START = dt.date(2025, 1, 1)
PERIOD_ENDS = [dt.date(2025, 3, 31), dt.date(2025, 6, 30), dt.date(2025, 9, 30),
               dt.date(2025, 12, 31), dt.date(2026, 2, 15), dt.date(2025, 5, 31),
               dt.date(2025, 8, 31), dt.date(2025, 11, 30), dt.date(2026, 1, 31),
               dt.date(2026, 3, 31)]
THRESHOLD = 500000  # 5.000,00 EUR, "über" = strictly greater
HEADER = ["Buchungsdatum", "Beleg-Nr.", "Konto", "Bezeichnung", "Betrag (EUR)"]
DESCS = [
    "Büromaterial Rechnung", "Software-Lizenz Jahresgebühr", "Reisekosten Dienstreise",
    "Wartung Laborgeräte", "Literaturbeschaffung", "Reinigungsdienst Monatspauschale",
    "Catering Fachtagung", "Druckkosten Broschüre", "Porto und Versand",
    "Telefon und Internet", "Reparatur Heizungsanlage", "Fortbildung Seminargebühr",
    "Mitgliedsbeitrag Fachverband", "Strom Abschlag", "Gerätemiete Kopierer",
    "Gutachterhonorar", "Hilfskraft Vergütung", "Verbrauchsmaterial Labor",
    "Bewirtung Gäste", "Zeitschriftenabonnement",
]
LARGE_DESCS = ["Beschaffung Messgerät", "Serverbeschaffung", "Anlieferung Laborausstattung",
               "Rahmenvertrag Wartung", "Gerüstbau Sanierung"]


def eur(cents):
    sign = "-" if cents < 0 else ""
    c = abs(cents)
    return "%s%s,%02d" % (sign, f"{c // 100:,}".replace(",", "."), c % 100)


def dstr(d):
    return d.strftime("%d.%m.%Y")


def build():
    """Returns (statements, cases). statements: list of dict(rows, accounts, end, n)."""
    rng = random.Random(SEED)
    stmts, cases = [], []
    for idx, n in enumerate(ROW_COUNTS, start=1):
        end = PERIOD_ENDS[idx - 1]
        accounts = [str(rng.randint(10000000, 99999999)) for _ in range(2 + idx % 3)]
        span = (end - PERIOD_START).days
        rows = []

        def add(d, acct, desc, cents):
            rows.append({"date": d, "acct": acct, "desc": desc, "cents": cents})

        # two bookings after the period end, 1-14 days
        for _ in range(2):
            add(end + dt.timedelta(days=rng.randint(1, 14)), rng.choice(accounts),
                rng.choice(DESCS), rng.randint(5000, 450000))
        # one on the end date itself (inclusive), one on the start date
        add(end, accounts[0], rng.choice(DESCS), rng.randint(5000, 450000))
        add(PERIOD_START, accounts[-1], rng.choice(DESCS), rng.randint(5000, 450000))
        # two large bookings inside the period (rule question)
        for _ in range(2):
            add(PERIOD_START + dt.timedelta(days=rng.randint(1, span - 1)), rng.choice(accounts),
                rng.choice(LARGE_DESCS), rng.randint(THRESHOLD + 100, 2500000))
        if idx % 3 == 0:  # exactly 5.000,00 is NOT "über" 5.000,00
            add(PERIOD_START + dt.timedelta(days=rng.randint(1, span - 1)), rng.choice(accounts),
                rng.choice(LARGE_DESCS), THRESHOLD)
        # Storno: negative, inside the period
        for _ in range(1 + idx // 5):
            add(PERIOD_START + dt.timedelta(days=rng.randint(1, span - 1)), rng.choice(accounts),
                "Storno " + rng.choice(DESCS), -rng.randint(5000, 200000))
        while len(rows) < n:
            add(PERIOD_START + dt.timedelta(days=rng.randint(0, span)), rng.choice(accounts),
                rng.choice(DESCS), rng.randint(5000, THRESHOLD - 1))
        assert len(rows) == n, (idx, len(rows), n)
        rows.sort(key=lambda r: (r["date"], rng.random()))
        for j, r in enumerate(rows, start=1):
            r["no"] = "B-%d-%06d" % (r["date"].year, 1000 * idx + j)
        stmts.append({"rows": rows, "accounts": accounts, "end": end, "n": n})

        fid = "stmt_%02d" % idx
        layout = "table" if idx % 2 == 1 else "text"
        file = "statements/%s.pdf" % fid
        period = "%s–%s" % (dstr(PERIOD_START), dstr(end))
        inp = [r for r in rows if PERIOD_START <= r["date"] <= end]
        # q1: sum per account
        after_accts = sorted({r["acct"] for r in rows if 1 <= (r["date"] - end).days <= 14})
        acct = after_accts[rng.randrange(len(after_accts))]  # period-end trap on this account
        total = sum(r["cents"] for r in inp if r["acct"] == acct)
        cases.append({"id": fid + "_q1", "file": file,
                      "question": "Wie hoch ist die Summe aller Buchungen auf Konto %s im Zeitraum vom %s bis zum %s (jeweils einschließlich)?"
                      % (acct, dstr(PERIOD_START), dstr(end)),
                      "expected": [{"label": "%s %s" % (acct, period), "amount_cents": total}],
                      "layout": layout})
        # q2: count of bookings
        cases.append({"id": fid + "_q2", "file": file,
                      "question": "Wie viele Buchungen enthält die Kontenübersicht im Zeitraum vom %s bis zum %s (jeweils einschließlich)?"
                      % (dstr(PERIOD_START), dstr(end)),
                      "expected": [{"label": "Anzahl Buchungen %s" % period, "count": len(inp)}],
                      "layout": layout})
        # q3: rule question
        big = [r for r in inp if r["cents"] > THRESHOLD]
        cases.append({"id": fid + "_q3", "file": file,
                      "question": "Welche Buchungen im Zeitraum vom %s bis zum %s über 5.000,00 € brauchen nach den Buchungsregeln eine Zweitfreigabe? Nenne die Beträge."
                      % (dstr(PERIOD_START), dstr(end)),
                      "expected": [{"label": r["no"], "amount_cents": r["cents"]} for r in big],
                      "layout": layout})
    return stmts, cases


def render_table(path, idx, st):
    from reportlab.lib import colors
    from reportlab.lib.pagesizes import A4
    from reportlab.lib.styles import getSampleStyleSheet
    from reportlab.platypus import Paragraph, SimpleDocTemplate, Spacer, Table, TableStyle
    doc = SimpleDocTemplate(path, pagesize=A4, invariant=1, title="Kontenübersicht %02d" % idx,
                            leftMargin=36, rightMargin=36, topMargin=40, bottomMargin=40)
    ss = getSampleStyleSheet()
    data = [HEADER] + [[dstr(r["date"]), r["no"], r["acct"], r["desc"], eur(r["cents"])] for r in st["rows"]]
    t = Table(data, repeatRows=1, colWidths=[75, 85, 65, 200, 80])
    t.setStyle(TableStyle([
        ("GRID", (0, 0), (-1, -1), 0.5, colors.grey),
        ("BACKGROUND", (0, 0), (-1, 0), colors.lightgrey),
        ("FONTSIZE", (0, 0), (-1, -1), 8),
        ("ALIGN", (4, 0), (4, -1), "RIGHT"),
    ]))
    doc.build([Paragraph("Kontenübersicht %02d" % idx, ss["Title"]),
               Paragraph("Konten: " + ", ".join(st["accounts"]), ss["Normal"]),
               Spacer(1, 12), t])


def render_text(path, idx, st):
    from reportlab.lib.pagesizes import A4
    from reportlab.pdfgen import canvas
    c = canvas.Canvas(path, pagesize=A4, invariant=1)
    c.setTitle("Kontenübersicht %02d" % idx)
    w, h = A4
    top, bottom, lh = h - 50, 50, 11

    def head(y, first):
        c.setFont("Courier-Bold", 10)
        if first:
            c.drawString(36, y, "Kontenübersicht %02d" % idx)
            y -= lh * 1.5
            c.setFont("Courier", 8)
            c.drawString(36, y, "Konten: " + ", ".join(st["accounts"]))
            y -= lh * 2
        c.setFont("Courier", 8)
        c.drawString(36, y, "%-13s %-13s %-8s %-40s %12s" % tuple(HEADER))
        return y - lh * 1.5

    y = head(top, True)
    for r in st["rows"]:
        if y < bottom:
            c.showPage()
            y = head(top, False)
        c.setFont("Courier", 8)
        c.drawString(36, y, "%-13s %-13s %-8s %-40s %12s" % (
            dstr(r["date"]), r["no"], r["acct"], r["desc"], eur(r["cents"])))
        y -= lh
    c.save()


RULES = """# Buchungsregeln für Drittmittel- und Sachkonten

Diese Regeln gelten für alle Buchungen auf Projekt- und Sachkonten der Einrichtung. Sie
ergänzen die Haushaltsordnung und gelten für Belege jeder Art, also für Eingangsrechnungen,
Gutschriften, Erstattungen und Stornobuchungen. Beträge werden in Euro mit zwei
Nachkommastellen geführt.

## 1. Geltungsbereich und Begriffe

Eine Buchung ist jede Bewegung auf einem Konto mit Buchungsdatum, Belegnummer, Konto,
Bezeichnung und Betrag. Maßgeblich für die Zuordnung zu einem Berichtszeitraum ist das
Buchungsdatum, nicht das Rechnungsdatum und nicht das Datum der Zahlung. Ein Berichtszeitraum
umfasst den ersten und den letzten Tag einschließlich. Buchungen, die nach dem letzten Tag des
Zeitraums liegen, gehören zum Folgezeitraum, auch wenn sie noch zu einem Beleg des
Berichtszeitraums gehören. Sie dürfen in keine Summe des Zeitraums eingehen.

Ein Storno ist eine Buchung mit negativem Betrag, die eine frühere Buchung ganz oder teilweise
aufhebt. Ein Storno wird mit dem Zeitraum verrechnet, in dem sein Buchungsdatum liegt. Es wird
nicht rückwirkend in den Zeitraum der ursprünglichen Buchung gerechnet.

## 2. Freigabestufen nach Betrag

Jede Buchung durchläuft eine Freigabe, deren Stufe vom Betrag abhängt. Maßgeblich ist der
Betrag der einzelnen Buchung, nicht die Summe mehrerer Buchungen desselben Lieferanten.

- Bis einschließlich 500,00 €: Freigabe durch die Kontoverantwortliche oder den Kontoverantwortlichen.
- Über 500,00 € bis einschließlich 5.000,00 €: Freigabe durch die Kontoverantwortliche oder den Kontoverantwortlichen und Sichtvermerk der Verwaltung.
- Über 5.000,00 €: Zweitfreigabe durch die Leitung der Einrichtung oder deren Vertretung zusätzlich zur Freigabe der Kontoverantwortlichen.
- Über 25.000,00 €: Zweitfreigabe und zusätzlich Beschluss des Haushaltsausschusses.

Die Schwellen sind scharf zu lesen. Eine Buchung über genau 5.000,00 € liegt nicht über
5.000,00 € und braucht deshalb keine Zweitfreigabe. Eine Buchung über 5.000,01 € braucht sie.
Die Stufe richtet sich nach dem Betrag ohne Vorzeichen. Ein Storno über mehr als 5.000,00 €
braucht dieselbe Zweitfreigabe wie die Buchung, die es aufhebt.

## 3. Zweitfreigabe

Die Zweitfreigabe wird vor der Zahlung erteilt und auf dem Beleg vermerkt. Fehlt sie bei einer
Buchung über 5.000,00 €, wird die Buchung als vorläufig gekennzeichnet und in der
Monatsübersicht gesondert aufgeführt. Die Leitung darf die Zweitfreigabe für wiederkehrende
Zahlungen aus einem Rahmenvertrag einmalig für die Vertragslaufzeit erteilen. Die einzelnen
Abrufe bleiben trotzdem Buchungen, die in der Übersicht der Zweitfreigaben erscheinen,
sobald ein Abruf die Schwelle überschreitet.

Die Zweitfreigabe darf nicht von der Person erteilt werden, die den Beleg erfasst oder die
erste Freigabe erteilt hat. Bei Verhinderung der Leitung tritt die Vertretung ein; die
Vertretung wird im Vertretungsplan der Verwaltung geführt.

## 4. Zuordnung zu Kostenarten

Jede Buchung wird anhand ihrer Bezeichnung einer Kostenart zugeordnet. Die Zuordnung ist für
die Berichte an Mittelgeber verbindlich.

| Bezeichnung enthält | Kostenart |
|---|---|
| Büromaterial, Porto, Druckkosten | Sachkosten Verwaltung |
| Software-Lizenz, Telefon und Internet | Sachkosten IT |
| Reisekosten, Bewirtung | Reise- und Veranstaltungskosten |
| Wartung, Reparatur, Gerätemiete | Instandhaltung und Miete |
| Literaturbeschaffung, Zeitschriftenabonnement | Literatur |
| Verbrauchsmaterial Labor | Verbrauchsmaterial |
| Hilfskraft Vergütung, Gutachterhonorar | Personal- und Honorarkosten |
| Beschaffung, Serverbeschaffung, Anlieferung | Investitionen |
| Strom, Reinigungsdienst | Betriebskosten |
| Fortbildung, Mitgliedsbeitrag | Fortbildung und Mitgliedschaften |

Ein Storno erhält die Kostenart der Buchung, die es aufhebt. Ist die ursprüngliche Buchung
nicht eindeutig zu bestimmen, wird die Kostenart nach der Bezeichnung des Stornos gewählt.
Enthält eine Bezeichnung mehrere der genannten Begriffe, gilt der zuerst genannte Begriff
der Tabelle von oben nach unten.

## 5. Investitionen

Als Investition gilt jede Beschaffung mit einem Betrag über 800,00 € netto, die dauerhaft
genutzt wird. Investitionen werden unabhängig von ihrer Höhe im Inventarverzeichnis erfasst.
Liegt der Betrag über 5.000,00 €, ist neben der Zweitfreigabe eine Vergleichsabfrage mit
mindestens drei Angeboten nachzuweisen. Bei Beträgen über 25.000,00 € wird die Beschaffung
ausgeschrieben, sofern nicht ein Ausnahmetatbestand der Vergabeordnung greift.

Geräte, die aus Drittmitteln beschafft werden, bleiben bis zum Ende der Zweckbindung dem
Projekt zugeordnet. Die Inventarnummer wird auf dem Beleg ergänzt. Ohne Inventarnummer darf
eine Investition nicht abgeschlossen werden.

## 6. Reisekosten und Bewirtung

Reisekosten werden nur gebucht, wenn eine genehmigte Dienstreise vorliegt. Der Reiseantrag
ist dem Beleg beizufügen. Bewirtungskosten werden nur für dienstliche Anlässe gebucht und
benötigen eine Teilnehmerliste. Pro Person gilt eine Obergrenze von 40,00 €, die bei
Fachtagungen mit externen Gästen auf 60,00 € steigt. Überschreitungen werden nicht erstattet,
sondern vom Konto des Verantwortlichen getragen.

Bewirtung über 5.000,00 € insgesamt, etwa bei einer Fachtagung, braucht wie jede andere
Buchung über dieser Schwelle die Zweitfreigabe. Das Catering einer Fachtagung wird dann in der
Regel mit einer Sammelrechnung gebucht, die genau eine Buchung bildet.

## 7. Periodische Zahlungen und Abschläge

Abschläge für Strom, Telefon und Internet sowie Mietzahlungen werden in dem Monat gebucht, für
den sie gelten. Fällt die Zahlung in den Folgemonat, bleibt das Buchungsdatum des Monats
maßgeblich, in dem der Beleg erfasst wurde. Jahresgebühren, etwa für Software-Lizenzen oder
Mitgliedsbeiträge, werden einmal im Jahr in voller Höhe gebucht und nicht auf Monate verteilt.

Nachzahlungen und Gutschriften aus Abrechnungen werden als eigene Buchung erfasst. Eine
Gutschrift ist kein Storno, auch wenn sie einen negativen Betrag trägt, sofern sie keine
einzelne Buchung aufhebt. In Auswertungen werden Gutschriften und Stornos trotzdem gleich
behandelt: Sie mindern die Summe des Zeitraums, in dem sie gebucht sind.

## 8. Belege

Jede Buchung trägt eine eindeutige Belegnummer. Die Belegnummer besteht aus dem Buchstaben B,
dem Buchungsjahr und einer sechsstelligen laufenden Nummer. Belegnummern werden nicht
wiederverwendet. Ein Storno erhält eine neue Belegnummer und verweist in der Bezeichnung auf
die aufgehobene Buchung. Originalbelege werden zehn Jahre aufbewahrt, Drittmittelbelege
mindestens bis zum Ablauf der vom Mittelgeber festgelegten Frist, in der Regel zehn Jahre
nach der Schlussabrechnung.

Fehlt ein Beleg, wird die Buchung nicht gelöscht. Sie bleibt mit dem Vermerk fehlender
Beleg bestehen, bis der Beleg nachgereicht wird oder die Verwaltung die Buchung durch ein
Storno aufhebt. Die Kontoverantwortlichen werden bei einem fehlenden Beleg schriftlich
erinnert, nach 30 Tagen zusätzlich die Leitung.

## 9. Monats- und Periodenabschluss

Zum Monatsende prüft die Verwaltung alle Buchungen des Monats auf Vollständigkeit der
Freigaben. Buchungen, die zwar im Monat belegt sind, aber erst nach dem Monatsletzten
verbucht werden, zählen zum Folgemonat. Nach dem Abschluss eines Berichtszeitraums werden
keine Buchungen mehr in diesen Zeitraum eingestellt; Korrekturen erfolgen als Storno im
laufenden Zeitraum.

Die Summe pro Konto wird aus den einzelnen Buchungen des Zeitraums gebildet. Gedruckte
Summenzeilen gibt es in der Kontenübersicht nicht, weil sie bei Korrekturen veralten. Wer
eine Kontosumme braucht, rechnet sie aus den Buchungen. Die Anzahl der Buchungen eines
Zeitraums ergibt sich ebenfalls aus den Zeilen der Übersicht, einschließlich der Stornos.

## 10. Prüfung und Stichproben

Die Verwaltung zieht je Quartal eine Stichprobe von mindestens fünf Prozent der Buchungen,
mindestens aber zehn Buchungen. Alle Buchungen über 5.000,00 € werden vollständig geprüft.
Geprüft werden Freigabe, Kostenart, Belegnummer und Beleg. Auffälligkeiten werden der
Leitung gemeldet. Wiederholte Verstöße führen zum Entzug der Anordnungsbefugnis für das
betroffene Konto.

Bei der Prüfung gilt: Ein Betrag genau auf der Schwelle wird nicht beanstandet, wenn die
Freigabe der darunterliegenden Stufe vorliegt. Ein Betrag knapp über der Schwelle wird immer
nach der höheren Stufe beurteilt. Die Prüfung vergleicht den gebuchten Betrag mit dem Betrag
auf dem Beleg und beanstandet jede Abweichung von mehr als einem Cent.

## 11. Ausnahmen

Ausnahmen von den Freigabestufen sind nur mit schriftlicher Zustimmung der Leitung und der
Verwaltung möglich. Sie werden mit Begründung zum Beleg genommen und in der
Ausnahmenliste geführt. Für Notfälle, etwa einen Heizungsausfall im Winter, darf die
Kontoverantwortliche oder der Kontoverantwortliche die Reparatur sofort beauftragen. Die
Freigaben werden unverzüglich nachgeholt, spätestens innerhalb von fünf Arbeitstagen.

Rahmenverträge bis 25.000,00 € Jahresvolumen werden von der Leitung genehmigt. Die einzelnen
Abrufe erhalten die Freigabestufe, die ihrem Betrag entspricht.

## 12. Zusammenfassung der Schwellen

Die wichtigsten Schwellen im Überblick: 500,00 € Sichtvermerk der Verwaltung, 800,00 €
Inventarisierung, 5.000,00 € Zweitfreigabe und drei Vergleichsangebote, 25.000,00 €
Haushaltsausschuss und Ausschreibung. Für alle Schwellen gilt: Maßgeblich ist der Betrag der
einzelnen Buchung, und ein Betrag genau auf der Schwelle gehört noch zur niedrigeren Stufe.
"""


def write_all():
    stmts, cases = build()
    for sub in ("statements", "rules"):
        os.makedirs(os.path.join(HERE, sub), exist_ok=True)
    for idx, st in enumerate(stmts, start=1):
        path = os.path.join(HERE, "statements", "stmt_%02d.pdf" % idx)
        (render_table if idx % 2 == 1 else render_text)(path, idx, st)
    with open(os.path.join(HERE, "rules", "rules_booking.md"), "w", encoding="utf-8") as f:
        f.write(RULES)
    with open(os.path.join(HERE, "cases.jsonl"), "w", encoding="utf-8") as f:
        for c in cases:
            f.write(json.dumps(c, ensure_ascii=False) + "\n")
    print("wrote %d statements, %d cases" % (len(stmts), len(cases)))


def verify():
    """Recompute every expected value independently from the row data."""
    stmts, _ = build()
    with open(os.path.join(HERE, "cases.jsonl"), encoding="utf-8") as f:
        cases = [json.loads(line) for line in f if line.strip()]
    bad = 0
    for c in cases:
        fid, q = c["id"].rsplit("_q", 1)
        st = stmts[int(fid.split("_")[1]) - 1]
        end = st["end"]
        if not os.path.exists(os.path.join(HERE, c["file"])):
            print("missing", c["file"]); bad += 1
        inp = [r for r in st["rows"] if r["date"] >= PERIOD_START and r["date"] <= end]
        if q == "1":
            acct = c["expected"][0]["label"].split(" ")[0]
            if not any(r["acct"] == acct and 1 <= (r["date"] - end).days <= 14 for r in st["rows"]):
                print(c["id"], "asked account has no booking after period end"); bad += 1
            want = [{"label": c["expected"][0]["label"],
                     "amount_cents": sum(r["cents"] for r in inp if r["acct"] == acct)}]
        elif q == "2":
            want = [{"label": c["expected"][0]["label"], "count": len(inp)}]
        else:
            want = [{"label": r["no"], "amount_cents": r["cents"]} for r in inp if r["cents"] > THRESHOLD]
            if not want:
                print(c["id"], "has no rule matches"); bad += 1
        if want != c["expected"]:
            print("MISMATCH", c["id"], want, c["expected"]); bad += 1
    for i, st in enumerate(stmts, start=1):
        after = [r for r in st["rows"] if 1 <= (r["date"] - st["end"]).days <= 14]
        if len(after) < 2 or not any(r["cents"] < 0 for r in st["rows"]) or len(st["rows"]) != ROW_COUNTS[i - 1]:
            print("fixture invariant broken in stmt_%02d" % i); bad += 1
        if len(st["accounts"]) not in (2, 3, 4):
            print("account count", i); bad += 1
    print("verified %d cases, %d problems" % (len(cases), bad))
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(verify() if "--verify" in sys.argv[1:] else (write_all() or 0))
