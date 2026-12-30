# Etappe 9c: Sprachmodell (Version 0.15.0)

Vorgaben des Projektinhabers: klein, nur lokal, ohne Grafikkarte gut laufend, GPU zuschaltbar, Deutsch und Englisch,
Funde nur als Vorschlag mit Fundstelle, keine Passwörter an das Modell.

## Messung

Beispiele: `internal/model/testdata/examples.json` (48, zum Abstimmen der Anweisung) und `control.json` (21, erst danach
einmal gemessen). Beide je zur Hälfte deutsch und englisch, etwa ein Drittel davon ohne etwas zu finden, dazu Fallen wie
„früher zuständig", „nicht zuständig", Datum statt Frist und Text, der dem Modell etwas befehlen will. Alle Namen sind erfunden.
Gemessen mit `tools/modelbench` auf vier Prozessorkernen ohne Grafikkarte, alle Modelle in 4 Bit.

Erster Vergleich mit derselben einfachen Anweisung, 58 erwartete Angaben:

| Modell | richtig | falsch | übersehen | je Absatz (Median) | Arbeitsspeicher |
|---|---|---|---|---|---|
| Qwen3.5 0.8B | 19 | 24 | 39 | 0,4 s | 1,0 GB |
| Qwen3.5 2B | 41 | 31 | 17 | 2,0 s | 2,1 GB |
| **Qwen3.5 4B** | **51** | **11** | **7** | 3,9 s | 4,6 GB |
| Gemma 4 E2B (QAT) | 42 | 10 | 16 | 3,0 s | 4,1 GB |
| Granite 4.0 H Micro (3B) | 37 | 25 | 21 | 3,1 s | 3,9 GB |

Ministral 3 3B und SmolLM3 3B waren nach gut drei Minuten nicht fertig und damit deutlich langsamer; sie sind nicht bewertet.

Gewählt: **Qwen3.5 4B** (Apache 2.0). Mit der endgültigen Anweisung und den Prüfungen:

| Beispiele | richtig | falsch | übersehen | je Absatz (Median) |
|---|---|---|---|---|
| zum Abstimmen (59 Angaben) | 50 | 6 | 9 | 3,7 s |
| Kontrolle (24 Angaben) | 21 | 3 | 3 | 5,5 s |

Den Text mit Befehlen an das Modell hat es in beiden Reihen nicht befolgt. Die Kontrolle ist klein: Sie zeigt die Größenordnung, nicht mehr.
`tests/model/run.sh` wiederholt sie in der CI mit dem echten Container und verlangt mindestens 80 % richtige Antworten und 65 % gefundene Angaben.

## Aufbau

- **Abgeschottet:** eigener Container (llama.cpp) ohne Netz, ohne Datenbank, ohne root, schreibgeschützt. Der Sammler spricht über einen
  Socket in einem gemeinsamen Volume mit ihm. Das Modell lädt ein anderer Container einmal von Docker Hub; ohne richtige Prüfsumme wird es nie verwendet.
- **Nur, was die Regeln nicht lesen:** `Passages` nimmt Absätze, die bekannte Server oder Webseiten nennen oder unter deren
  Überschrift stehen, ohne Zeilen mit Bezeichnung (die liest die Regel), nach dem Bereinigen. Höchstens 1500 Zeichen und sechs
  Namen je Absatz, 3000 Absätze je Quelle; der Rest ist an der Quelle als „nur mit festen Regeln gelesen" gezählt.
- **Warteschlange:** `model_questions`. Ein Absatz steht dort, bis er gelesen ist, danach nur Prüfsumme und Antwort. Jeder Absatz wird einmal
  gefragt; antwortet das Modell nicht, wartet er. Nach drei Fehlern zählt er als nicht gelesen.
- **Geprüft statt geglaubt** (`check`, `Items`): Die Form der Antwort ist erzwungen; jedes Zitat muss wörtlich als ganze Wörter im Absatz
  stehen; Fristen müssen eine Dauer sein; Zuständige müssen wie ein Name aussehen; Mail-Adressen kommen nur aus dem Absatz und nur, wenn der Nachname darin steht.
- **Sichtbar:** An der Fundstelle steht, dass das Modell es war; die Seite „Quellen" zeigt, ob es läuft und was noch wartet.
- **Webseitenbesuch:** Das Modell wird nur gefragt, wenn die Regeln keinen Namen finden (Datenschutz-Kontakte und Adressen ohne Namen zählen
  dafür nicht), höchstens vier Stücke je Webseite, die aussichtsreichsten zuerst; nur Zuständige zählen. Seit 0.18.0 hat es dafür eine eigene
  Anweisung (`taskPage`): Institut, Abteilung oder Verein und wer leitet, nicht die übrigen Personen einer Teamseite.
  Gemessen mit demselben Modell: `pages.json` (zum Abstimmen, 17 Angaben) 16 richtig, 1 falsch; `pages_control.json` (Kontrolle, 20 Angaben)
  18 richtig, 0 falsch, 2 übersehen (beide „Datenschutz: Name", das liest jetzt die Regel). Median 7 bis 9 s je Stück auf vier Kernen.
- **Entscheidungen bleiben:** Verworfenes kommt auch nach einer kleinen Änderung am Absatz nicht wieder. Personen verschwinden, sobald
  sie nirgends mehr stehen und das Modell alles gelesen hat (`sweep`).

## Grenzen

- Ein anderes Modell fragt nur neue und geänderte Absätze neu. Eine neue Fassung der Anweisung (`model.Version`) fragt alles neu.
- Mit Grafikkarte ist es nicht gemessen; `docker-compose.gpu.yml` ist nur auf gültigen Aufbau geprüft.
- Rechtsgrundlagen liest nur die Regel: Dort zählt der genaue Buchstabe, nicht der Sinn.
