// The self-service shop (ADR-0312).
//
// A module, so it can reuse theme.js's palette derivation rather than repeat it.
// That reuse is the point: --accent-ink decides whether a button's label is
// readable on whatever colour somebody picked, and a second implementation of it
// is a second place for that to be wrong.
//
// One page with two halves: the catalogue somebody is the audience for, and the
// orders they placed. It reads five endpoints and holds no state the server does
// not already have, which is why it can be reloaded at any point without losing
// anything.
//
// Language follows the browser (ADR-0313),
// on the condition that record names: every string below exists in every locale
// the page offers, held by TestPortalCatalogueIsComplete. A missing key would
// otherwise reach a customer, who cannot act on a review signal.

import { applyAccent } from './theme.js';
import { renderMarkdown } from './markdown.js';
import { drawIcon } from './shop-icons.js';

const STRINGS = {
  de: {
    'tile.find': "Wie können wir Ihnen helfen?",
    'tile.categories': "Alle Kategorien",
    'tile.groups': "Alle Produktgruppen",
    'tile.showAll': "Alle {n} Elemente anzeigen",
    'tile.showLess': "Weniger anzeigen",
    'tile.package': "Paket",
    'tile.parts': "Paket enthält {n} Elemente",
    'tile.none': "Keine Marktleistung passt zu dieser Auswahl.",
    'tile.scroll': "Weitere anzeigen",
    'page.back': "Zurück zum Katalog",
    'page.title': "Bestellen",
    'page.summary': "Bestellung für",
    'page.scope': "Leistungsumfang",
    'page.details': "Spezifikation",
    'page.included': "Immer enthalten",
    'page.options': "Optional verfügbar",
    'page.approval': "Genehmigung",
    'page.more': "Zusatzinformationen",
    'page.form': "Optionen wählen Sie im Warenkorb dazu; dort erfassen Sie auch die Angaben zur Bestellung.",
    'page.favourite': "Favorit",
    'portal.title': 'Shop',
    'portal.catalog': 'Katalog',
    'portal.orders': 'Meine Bestellungen',
    'portal.loading': 'Shop wird geladen …',
    'portal.none': 'Ihnen ist kein Katalog zugeordnet.',
    'portal.none.hint': 'Wenden Sie sich an die Stelle, die Ihren Zugang eingerichtet hat.',
    'portal.empty': 'Dieser Katalog enthält zurzeit nichts Bestellbares.',
    'portal.includes': 'Enthalten',
    'portal.options': 'Zusätzlich wählbar',
    'portal.order': 'Bestellen',
    'portal.ordering': 'Wird bestellt …',
    'portal.placed': 'Bestellt am',
    'portal.approval': 'Genehmigung nötig',
    'portal.back': 'Zurück zu atlas',
    'portal.held': 'Haben Sie bereits',
    'portal.held.since': 'seit',
    'portal.blockedBy': 'Wartet auf',
    'portal.reason': 'Begründung',
    'portal.retry': 'Erneut versuchen',
    'portal.failed': 'Das hat nicht geklappt.',
    'portal.cancel': 'Stornieren',
    'portal.cancelling': 'Wird storniert …',
    'order.cancelled': 'Storniert',
    'status.cancelled': 'Storniert',
    'portal.return': 'Zurückgeben',
    'portal.returning': 'Wird zurückgegeben …',
    'status.returning': 'Wird zurückgegeben',
    'status.returned': 'Zurückgegeben',
    'portal.return.sure': 'Diese Leistung wirklich zurückgeben? Der Zugang wird entzogen.',
    'status.returnFailed': 'Rücknahme gescheitert',
    'status.pending': 'Wartet',
    'status.running': 'Läuft',
    'status.done': 'Erledigt',
    'status.skipped': 'Bereits vorhanden',
    'status.failed': 'Störung',
    'status.rejected': 'Abgelehnt',
    'status.abandoned': 'Aufgegeben',
    'status.blocked': 'Blockiert',
    'order.running': 'In Arbeit',
    'proc.open': 'Prozess ansehen',
    'position.named': '{label} «{name}»',
    'proc.none.order': 'Zu diesem Auftrag ist keine laufende Prozessinstanz zu finden: Entweder wurde noch keine gestartet, sie ist bereits beendet, oder die Aufbewahrung hat sie entfernt.',
    'proc.archived': 'Der Prozess zu diesem Auftrag steht nur noch im ausgelagerten Ereignisprotokoll. Dieser Server hat ihn nicht mehr und kann ihn nicht anzeigen.',
    'proc.asking': 'Wird abgefragt …',
    'proc.slow': 'Der Server hat auf die Suche nach dem Prozess nicht rechtzeitig geantwortet. Der Auftrag selbst ist davon nicht betroffen; bitte später erneut versuchen.',
    'task.by.fixed': 'Genehmigung durch',
    'task.by.role': 'Genehmigung durch die Gruppe',
    'task.by.superior': 'Genehmigung durch die vorgesetzte Person',
    'task.waits.person': 'wartet auf',
    'task.waits.group': 'wartet auf die Gruppe',
    'task.open': 'von allen übernehmbar',
    'task.due': 'fällig am',
    'task.work': 'Erledigen',
    'task.complete': 'Abschliessen',
    'task.completing': 'Wird abgeschlossen …',
    'task.noForm': 'Diese Aufgabe fragt nichts ab. Abschliessen meldet sie als erledigt.',
    'task.formFailed': 'Das Formular dieser Aufgabe konnte nicht geladen werden.',
    'task.truncated': 'Nicht alle offenen Aufgaben konnten gelesen werden. Aufträge, in denen Sie eine Aufgabe halten, fehlen hier möglicherweise.',
    'task.held': 'zur Bearbeitung',
    'step.back': 'Zurück',
    'step.to': 'Weiter zu',
    'order.completed': 'Abgeschlossen',
    'order.partial': 'Teilweise erfüllt',
    'order.unfulfilled': 'Nicht erfüllt',
    'nav.catalog': 'Katalog',
    'nav.services': 'Meine Leistungen',
    'nav.team': 'Mein Team',
    'nav.org': 'Organisation',
    'report.from': 'Bestellt ab',
    'report.to': 'Bestellt bis',
    'report.show': 'Anzeigen',
    'report.loading': 'Bericht wird berechnet …',
    'report.failed': 'Der Bericht konnte nicht gelesen werden.',
    'report.notice': 'Dieser Bericht nennt Personen. Jeder Abruf wird protokolliert.',
    'report.csvHeld': 'Bezüge als CSV',
    'report.csvPositions': 'Positionen als CSV',
    'report.catalog': 'Katalog',
    'report.kpi.people': 'Personen',
    'report.kpi.held': 'Aktive Bezüge',
    'report.kpi.ordered': 'Bestellte Positionen',
    'report.kpi.met': 'Lieferfrist eingehalten',
    'report.kpi.overdue': 'Überfällig',
    'report.people': 'Personen und ihre Bezüge',
    'report.positions': 'Positionen im Zeitraum',
    'report.none': 'Keine Positionen in diesem Zeitraum.',
    'report.col.person': 'Person',
    'report.col.held': 'Bezieht',
    'report.col.ordered': 'Bestellt',
    'report.col.open': 'Offen',
    'report.col.overdue': 'Überfällig',
    'report.col.date': 'Bestellt am',
    'report.col.product': 'Leistung',
    'report.col.level': 'Servicestufe',
    'report.col.lead': 'Arbeitstage',
    'report.col.verdict': 'Stand',
    'verdict.met': 'eingehalten',
    'verdict.missed': 'verpasst',
    'verdict.overdue': 'überfällig',
    'verdict.open': 'offen',
    'verdict.awaitingApproval': 'wartet auf Genehmigung',
    'verdict.failed': 'fehlgeschlagen',
    'verdict.noPromise': 'ohne Servicestufe',
    'verdict.unmeasured': 'nicht messbar',
    'nav.help': 'Hilfe',
    'col.category': 'Kategorie',
    'col.group': 'Produktgruppe',
    'group.all': 'Alle Gruppen',
    'group.none': 'Ohne Gruppe',
    'col.offering': 'Marktleistung',
    'col.options': 'Optional',
    'col.service': 'Service',
    'act.back': '< zurück',
    'act.discard': 'Auftrag löschen',
    'act.toBasket': 'In den Warenkorb >',
    'ref.mark': 'Externes Portal',
    'ref.open': 'Zum Portal',
    'ref.note': 'Wird in einem anderen Portal bezogen und hier nicht bestellt. Der Link öffnet das Portal in einem neuen Fenster.',
    'ref.newTab': 'öffnet in einem neuen Tab',
    'act.place': 'bestellen >',
    'act.cancelLines': 'Leistung(en) kündigen',
    'act.changeLine': 'Leistung mutieren',
    'basket.title': 'Warenkorb',
    'basket.empty': 'Der Warenkorb ist leer.',
    'basket.count': 'Im Warenkorb',
    'for.order': 'Bestellen für:',
    'for.approve': 'Genehmigen für:',
    'for.search': 'Person suchen',
    'for.self': 'mich selbst',
    'for.hits': 'Personen',
    'for.none': 'Niemand mit diesem Namen. Kennung, Benutzername oder Mailadresse geht auch.',
    'for.clear': 'Wieder für mich selbst bestellen',
    'cfg.title': 'Angaben zu dieser Leistung',
    'cfg.loading': 'Formular wird geladen …',
    'cfg.failed': 'Dieses Formular lässt sich nicht laden. Bestellen ist weiterhin möglich; die Angaben fehlen dann.',
    'cfg.taken': 'Ein Name in diesem Formular ist bereits vergeben. Bitte wählen Sie einen anderen.',
    'avail.checking': '{label}: «{value}» wird geprüft …',
    'avail.free': '{label}: «{value}» ist noch frei.',
    'avail.taken': '{label}: «{value}» ist bereits vergeben. Bitte wählen Sie einen anderen Namen.',
    'avail.invalid': '{label}: {message}',
    'avail.unknown': '{label}: Ob «{value}» frei ist, lässt sich gerade nicht prüfen. Bestellen ist möglich; die Bereitstellung prüft es erneut.',
    'cfg.invalid': 'Einige Angaben sind noch nicht vollständig. Bitte korrigieren Sie sie vor dem Bestellen.',
    'line.withdraw': 'Position zurückziehen',
    'line.withdrawing': 'Wird zurückgezogen …',
    'line.details': 'Angaben ändern',
    'line.save': 'Angaben speichern',
    'line.saving': 'Wird gespeichert …',
    'line.close': 'Abbrechen',
    'line.amended': 'Korrigiert',
    'line.amendedFrom': 'vorher',
    'action.sure': 'Wirklich auslösen:',
    'action.send': 'Absenden',
    'action.sending': 'Wird gesendet …',
    'action.sent': 'Angefordert:',
    'action.change': 'Ändern',
    'action.gone': 'Keine Ereignisse mehr möglich',
    'info.price': 'Kosten',
    'price.none': 'Der Katalog nennt keine Kosten.',
    'cat.none': 'Ohne Kategorie',
    // The single-user mode: the catalogue is readable and an order is not
    // possible, because an order belongs to somebody.
    'noid.title': 'Bestellen ist ohne Anmeldung nicht möglich.',
    'noid.hint': 'Eine Bestellung gehört jemandem. Ohne Anmeldung gibt es niemanden, dem sie gehört, und niemanden, der benachrichtigt wird. Der Katalog steht hier zum Ansehen; für eine Bestellung startet man den Server mit --auth.',
    'cat.all': 'Alle',
    'tbl.person': 'Person',
    'note.included': 'Fest enthalten — nicht abwählbar.',
    'note.missingPart': 'Nicht mehr bezogen — einzeln nachbestellen.',
    'window.later': 'Bestellbar ab',
    'window.over': 'Nicht mehr bestellbar seit',
    'window.until': 'Bestellbar bis',
    'variant.label': 'Ausführung',
    'variant.many': 'Mehrere Ausführungen möglich — jede angekreuzte ist eine eigene Position.',
    'variant.one': 'Genau eine Ausführung wählen.',
    'variant.missing': 'Bitte wählen Sie zuerst für jede Position eine Ausführung.',
    'info.title': 'Angaben zum Service',
    'info.close': 'Schliessen',
    'factsheet.offering': 'Beschreibung der Marktleistung',
    'factsheet.included': 'Inkludierte Services',
    'factsheet.optional': 'Optionale Services',
    'factsheet.noDescription': 'Keine Beschreibung erfasst.',
    'factsheet.copy': 'Kopieren',
    'factsheet.copied': 'In die Zwischenablage kopiert.',
    'factsheet.copyFailed': 'Kopieren hat nicht geklappt; bitte den Text markieren und kopieren.',
    'factsheet.print': 'Drucken',
    'info.id': 'Kennung',
    'factsheet.version': 'Stand',
    'info.approval': 'Genehmigung',
    'info.none': 'keine',
    'info.repeatable': 'Mehrfach beziehbar',
    'info.yes': 'ja',
    'info.no': 'nein',
    'services.none': 'Sie beziehen zurzeit keine Leistungen.',
    'services.notHeld': 'Nicht bezogen',
    'services.held': 'Vorhanden',
    'services.ready': 'Bereit',
    'services.progress': 'Im Aufbau: {done} von {total} bereit',
    'services.col.service': 'Leistung',
    'services.col.qty': 'Menge',
    'services.col.since': 'Seit',
    'services.col.order': 'Bestellung',
    'services.count': '{n} vorhanden',
    'services.building': '{n} im Aufbau',
    'services.part.goneSince': 'inzwischen nicht mehr vorhanden',
    'services.incomplete': 'Unvollständig: {done} von {total} vorhanden',
    'services.phase.incomplete': 'Unvollständig',
    'services.parts': 'Bestandteile',
    'services.part.held': 'Vorhanden',
    'services.part.gone': 'Nicht mehr vorhanden',
    'services.part.notHeld': 'Nicht bezogen',
    'services.part.notChosen': 'Nicht gewählt',
    'services.part.included': 'inkludiert',
    'services.part.option': 'Option',
    'services.orders': 'Bestellungen',
    'services.olderOrders': 'Frühere Bestellungen anzeigen ({n})',
    'services.olderHide': 'Frühere Bestellungen ausblenden',
    'services.since': 'seit {n}',
    'link.copy': 'Link kopieren',
    'link.copied': 'Link kopiert.',
    'link.copyFailed': 'Der Link konnte nicht kopiert werden.',
    'services.who': 'Für wen',
    'services.who.me': 'Für mich',
    'services.who.others': 'Für andere',
    'services.who.all': 'Für alle',
    'services.phase': 'Status',
    'services.phase.all': 'Alle Status',
    'services.phase.ready': 'Bereit',
    'services.phase.building': 'Im Aufbau',
    'services.phase.task': 'Aufgabe offen',
    'services.phase.ended': 'Beendet',
    'services.find': 'Leistung, Person oder Bestellung suchen',
    'services.noMatch': 'Keine Leistung entspricht dem Filter.',
    'services.for': 'Für',
    'services.taskOpen': 'Aufgabe offen',
    'services.actions': 'Mögliche Ereignisse',
    'services.noOrder': 'Die Bestellung zu dieser Leistung ist nicht mehr gespeichert.',
    'services.col.detail': 'Details',
    'services.tasksHidden': '{n} Leistung(en) ausserhalb des Filters warten auf eine Aufgabe von Ihnen.',
    'services.showTasks': 'Anzeigen',
    'fav.mark': 'Als Favorit merken',
    'act.add': 'In den Warenkorb legen',
    'act.remove': 'Aus dem Warenkorb nehmen',
    'fav.clear': 'Favorit entfernen',
    'fav.only': 'Nur Favoriten',
    'fav.none': 'Sie haben nichts als Favorit gemerkt.',
    'fav.unresolved': 'Favoriten, die dieser Katalog nicht führt',
    'fav.full': 'Mehr Favoriten als ein Konto führen darf. Entfernen Sie einen, bevor Sie einen weiteren merken.',
    'find.label': 'Leistung suchen',
    'find.hint': 'Name, Abkürzung oder wofür Sie es brauchen',
    'find.none': 'Keine Leistung entspricht der Suche.',
    'find.hits': 'Treffer',
    'find.clear': 'Suche zurücksetzen',
    'find.where': 'in',
    // The sign-in, for a shop that enforces one. Every string here is read by
    // somebody who is not an operator and has no server log to consult, so each
    // one names what to do next rather than what went wrong.
    'signin.title': 'Bitte melden Sie sich an',
    'signin.hint': 'Dieser Shop zeigt Ihnen den Katalog, der Ihnen zugeordnet ist, und Ihre eigenen Aufträge. Dazu muss er wissen, wer Sie sind.',
    'signin.user': 'Benutzername',
    'signin.password': 'Passwort',
    'signin.submit': 'Anmelden',
    'signin.busy': 'Wird angemeldet …',
    'signin.wrong': 'Benutzername oder Passwort stimmt nicht.',
    'signin.throttled': 'Zu viele Versuche — das Passwort wurde gar nicht geprüft. Warten Sie einige Minuten und versuchen Sie es dann erneut.',
    'signin.failed': 'Die Anmeldung liess sich nicht abschliessen. Versuchen Sie es erneut, oder wenden Sie sich an die Stelle, die Ihren Zugang eingerichtet hat.',
    'signin.expired': 'Ihre Anmeldung ist abgelaufen. Bitte melden Sie sich erneut an.',
    'signin.sso': 'Anmelden mit',
    'signin.ssoFailed': 'Die Anmeldung über Ihren Identitätsanbieter hat nicht geklappt. Versuchen Sie es erneut, oder wenden Sie sich an die Stelle, die Ihren Zugang eingerichtet hat.',
    'signin.or': 'oder mit Benutzername und Passwort',
    'signin.register': 'Noch kein Konto?',
    'signin.registerLink': 'Registrieren',
    'signin.forgot': 'Passwort vergessen?',
  },
  en: {
    'tile.find': "How can we help you?",
    'tile.categories': "All categories",
    'tile.groups': "All product groups",
    'tile.showAll': "Show all {n} items",
    'tile.showLess': "Show fewer",
    'tile.package': "Bundle",
    'tile.parts': "Bundle contains {n} items",
    'tile.none': "No offering matches this choice.",
    'tile.scroll': "Show more",
    'page.back': "Back to the catalogue",
    'page.title': "Order",
    'page.summary': "Order for",
    'page.scope': "Scope of service",
    'page.details': "Specification",
    'page.included': "Always included",
    'page.options': "Optionally available",
    'page.approval': "Approval",
    'page.more': "Additional information",
    'page.form': "You add options in the basket, where you also fill in the order details.",
    'page.favourite': "Favourite",
    'portal.title': 'Shop',
    'portal.catalog': 'Catalogue',
    'portal.orders': 'My orders',
    'portal.loading': 'Loading the shop …',
    'portal.none': 'No catalogue is assigned to you.',
    'portal.none.hint': 'Ask whoever set up your access.',
    'portal.empty': 'This catalogue currently offers nothing.',
    'portal.includes': 'Included',
    'portal.options': 'Also available',
    'portal.order': 'Order',
    'portal.ordering': 'Ordering …',
    'portal.placed': 'Ordered on',
    'portal.approval': 'Needs approval',
    'portal.back': 'Back to atlas',
    'portal.held': 'You already have this',
    'portal.held.since': 'since',
    'portal.blockedBy': 'Waiting for',
    'portal.reason': 'Reason',
    'portal.retry': 'Try again',
    'portal.failed': 'That did not work.',
    'portal.cancel': 'Cancel',
    'portal.cancelling': 'Cancelling …',
    'order.cancelled': 'Cancelled',
    'status.cancelled': 'Cancelled',
    'portal.return': 'Return',
    'portal.returning': 'Returning …',
    'status.returning': 'Being returned',
    'status.returned': 'Returned',
    'portal.return.sure': 'Really give this back? The access will be revoked.',
    'status.returnFailed': 'Return failed',
    'status.pending': 'Waiting',
    'status.running': 'In progress',
    'status.done': 'Done',
    'status.skipped': 'Already held',
    'status.failed': 'Failed',
    'status.rejected': 'Refused',
    'status.abandoned': 'Given up on',
    'status.blocked': 'Blocked',
    'order.running': 'In progress',
    'proc.open': 'View the process',
    'position.named': '{label} “{name}”',
    'proc.none.order': 'No running process instance was found for this order: either none has started yet, it has already finished, or retention has removed it.',
    'proc.archived': 'This order\'s process is only in the exported event log now. This server no longer holds it and cannot show it.',
    'proc.asking': 'Asking …',
    'proc.slow': 'The server did not answer the search for the process in time. The order itself is not affected; please try again later.',
    'task.by.fixed': 'Approval by',
    'task.by.role': 'Approval by the group',
    'task.by.superior': 'Approval by the line manager',
    'task.waits.person': 'waiting for',
    'task.waits.group': 'waiting for the group',
    'task.open': 'open to anyone',
    'task.due': 'due',
    'task.work': 'Work on it',
    'task.complete': 'Complete',
    'task.completing': 'Completing …',
    'task.noForm': 'This task asks for nothing. Completing it reports it as done.',
    'task.formFailed': 'The form of this task could not be loaded.',
    'task.truncated': 'Not every open task could be read. Orders in which you hold a task may be missing here.',
    'task.held': 'for you to handle',
    'step.back': 'Back',
    'step.to': 'On to',
    'order.completed': 'Completed',
    'order.partial': 'Partly fulfilled',
    'order.unfulfilled': 'Not fulfilled',
    'nav.catalog': 'Catalogue',
    'nav.services': 'My services',
    'nav.team': 'My team',
    'nav.org': 'Organisation',
    'report.from': 'Ordered from',
    'report.to': 'Ordered until',
    'report.show': 'Show',
    'report.loading': 'Computing the report …',
    'report.failed': 'The report could not be read.',
    'report.notice': 'This report names people. Every reading is recorded.',
    'report.csvHeld': 'Rights as CSV',
    'report.csvPositions': 'Positions as CSV',
    'report.catalog': 'Catalogue',
    'report.kpi.people': 'People',
    'report.kpi.held': 'Rights held',
    'report.kpi.ordered': 'Positions ordered',
    'report.kpi.met': 'Delivered on time',
    'report.kpi.overdue': 'Overdue',
    'report.people': 'People and what they hold',
    'report.positions': 'Positions in the period',
    'report.none': 'No positions in this period.',
    'report.col.person': 'Person',
    'report.col.held': 'Holds',
    'report.col.ordered': 'Ordered',
    'report.col.open': 'Open',
    'report.col.overdue': 'Overdue',
    'report.col.date': 'Ordered on',
    'report.col.product': 'Service',
    'report.col.level': 'Service level',
    'report.col.lead': 'Working days',
    'report.col.verdict': 'State',
    'verdict.met': 'met',
    'verdict.missed': 'missed',
    'verdict.overdue': 'overdue',
    'verdict.open': 'open',
    'verdict.awaitingApproval': 'awaiting approval',
    'verdict.failed': 'failed',
    'verdict.noPromise': 'no service level',
    'verdict.unmeasured': 'not measurable',
    'nav.help': 'Help',
    'col.category': 'Category',
    'col.group': 'Product group',
    'group.all': 'All groups',
    'group.none': 'No group',
    'col.offering': 'Offering',
    'col.options': 'Optional',
    'col.service': 'Service',
    'act.back': '< back',
    'act.discard': 'Discard order',
    'act.toBasket': 'Add to basket >',
    'ref.mark': 'External portal',
    'ref.open': 'Go to portal',
    'ref.note': 'Obtained in another portal and not ordered here. The link opens the portal in a new window.',
    'ref.newTab': 'opens in a new tab',
    'act.place': 'order >',
    'act.cancelLines': 'Cancel service(s)',
    'act.changeLine': 'Change service',
    'basket.title': 'Basket',
    'basket.empty': 'The basket is empty.',
    'basket.count': 'In the basket',
    'for.order': 'Order for:',
    'for.approve': 'Approve for:',
    'for.search': 'Find a person',
    'for.self': 'myself',
    'for.hits': 'people',
    'for.none': 'Nobody by that name. An id, username or mail address works too.',
    'for.clear': 'Order for myself again',
    'cfg.title': 'Details for this service',
    'cfg.loading': 'Loading the form …',
    'cfg.failed': 'This form cannot be loaded. Ordering still works; the details will be missing.',
    'cfg.taken': 'A name in this form is already taken. Please choose another one.',
    'avail.checking': '{label}: checking “{value}” …',
    'avail.free': '{label}: “{value}” is still free.',
    'avail.taken': '{label}: “{value}” is already taken. Please choose another name.',
    'avail.invalid': '{label}: {message}',
    'avail.unknown': '{label}: whether “{value}” is free cannot be checked right now. You can still order; provisioning checks it again.',
    'cfg.invalid': 'Some details are not complete yet. Please correct them before ordering.',
    'line.withdraw': 'Withdraw this position',
    'line.withdrawing': 'Withdrawing …',
    'line.details': 'Change the details',
    'line.save': 'Save the details',
    'line.saving': 'Saving …',
    'line.close': 'Cancel',
    'line.amended': 'Corrected',
    'line.amendedFrom': 'was',
    'action.sure': 'Really ask for this:',
    'action.send': 'Send',
    'action.sending': 'Sending …',
    'action.sent': 'Requested:',
    'action.change': 'Change',
    'action.gone': 'No more events can be asked of it',
    'info.price': 'Cost',
    'price.none': 'The catalogue names no cost.',
    'cat.none': 'Without a category',
    'noid.title': 'Ordering needs somebody to be.',
    'noid.hint': 'An order belongs to somebody. Without a sign-in there is nobody it belongs to and nobody to notify. The catalogue is here to be looked at; start the server with --auth to order from it.',
    'cat.all': 'All',
    'tbl.person': 'Person',
    'note.included': 'Always included — cannot be deselected.',
    'note.missingPart': 'No longer held — order it again on its own.',
    'window.later': 'Orderable from',
    'window.over': 'No longer orderable since',
    'window.until': 'Orderable until',
    'variant.label': 'Version',
    'variant.many': 'More than one version may be taken — each tick is its own position.',
    'variant.one': 'Choose exactly one version.',
    'variant.missing': 'Choose a version for every line before ordering.',
    'info.title': 'About this service',
    'info.close': 'Close',
    'factsheet.offering': 'About the offering',
    'factsheet.included': 'Included services',
    'factsheet.optional': 'Optional services',
    'factsheet.noDescription': 'No description recorded.',
    'factsheet.copy': 'Copy',
    'factsheet.copied': 'Copied to the clipboard.',
    'factsheet.copyFailed': 'Copying did not work; please select the text and copy it.',
    'factsheet.print': 'Print',
    'info.id': 'Identifier',
    'factsheet.version': 'Version',
    'info.approval': 'Approval',
    'info.none': 'none',
    'info.repeatable': 'May be held more than once',
    'info.yes': 'yes',
    'info.no': 'no',
    'services.none': 'You currently hold no services.',
    'services.notHeld': 'Not held',
    'services.held': 'Held',
    'services.ready': 'Ready',
    'services.progress': 'Being set up: {done} of {total} ready',
    'services.col.service': 'Service',
    'services.col.qty': 'Quantity',
    'services.col.since': 'Since',
    'services.col.order': 'Order',
    'services.count': '{n} held',
    'services.building': '{n} being set up',
    'services.part.goneSince': 'no longer held now',
    'services.incomplete': 'Incomplete: {done} of {total} held',
    'services.phase.incomplete': 'Incomplete',
    'services.parts': 'Parts',
    'services.part.held': 'Held',
    'services.part.gone': 'No longer held',
    'services.part.notHeld': 'Not held',
    'services.part.notChosen': 'Not chosen',
    'services.part.included': 'included',
    'services.part.option': 'option',
    'services.orders': 'Orders',
    'services.olderOrders': 'Show earlier orders ({n})',
    'services.olderHide': 'Hide earlier orders',
    'services.since': 'since {n}',
    'link.copy': 'Copy link',
    'link.copied': 'Link copied.',
    'link.copyFailed': 'The link could not be copied.',
    'services.who': 'For whom',
    'services.who.me': 'For me',
    'services.who.others': 'For others',
    'services.who.all': 'For everyone',
    'services.phase': 'Status',
    'services.phase.all': 'Any status',
    'services.phase.ready': 'Ready',
    'services.phase.building': 'Being set up',
    'services.phase.task': 'Task open',
    'services.phase.ended': 'Ended',
    'services.find': 'Search service, person or order',
    'services.noMatch': 'No service matches the filter.',
    'services.for': 'For',
    'services.taskOpen': 'Task open',
    'services.actions': 'Possible events',
    'services.noOrder': 'The order behind this service is no longer kept.',
    'services.col.detail': 'Details',
    'services.tasksHidden': '{n} service(s) outside the filter wait on a task of yours.',
    'services.showTasks': 'Show',
    'fav.mark': 'Mark as favourite',
    'act.add': 'Put in the basket',
    'act.remove': 'Take out of the basket',
    'fav.clear': 'Remove favourite',
    'fav.only': 'Favourites only',
    'fav.none': 'You have marked nothing as a favourite.',
    'fav.unresolved': 'Favourites this catalogue does not carry',
    'fav.full': 'That is more favourites than one account may keep. Remove one before marking another.',
    'find.label': 'Find a service',
    'find.hint': 'Name, abbreviation, or what you need it for',
    'find.none': 'No service matches the search.',
    'find.hits': 'matches',
    'find.clear': 'Clear search',
    'find.where': 'in',
    'signin.title': 'Please sign in',
    'signin.hint': 'This shop shows you the catalogue assigned to you, and your own orders. To do that it has to know who you are.',
    'signin.user': 'Username',
    'signin.password': 'Password',
    'signin.submit': 'Sign in',
    'signin.busy': 'Signing in …',
    'signin.wrong': 'That username or password is not right.',
    'signin.throttled': 'Too many attempts — the password was not checked at all. Wait a few minutes and try again.',
    'signin.failed': 'The sign-in could not be completed. Try again, or ask whoever set up your access.',
    'signin.expired': 'Your session has run out. Please sign in again.',
    'signin.sso': 'Sign in with',
    'signin.ssoFailed': 'Signing in with your identity provider did not work. Try again, or ask whoever set up your access.',
    'signin.or': 'or sign in with a username and password',
    'signin.register': 'No account yet?',
    'signin.registerLink': 'Register',
    'signin.forgot': 'Forgot password?',
  },
  // Français, pour les catalogues tenus en français. Vouvoiement partout, comme
  // dans l’allemand : le shop s’adresse à une personne qui commande pour son
  // travail, pas à un compte.
  fr: {
    'tile.find': "Comment pouvons-nous vous aider ?",
    'tile.categories': "Toutes les catégories",
    'tile.groups': "Tous les groupes de produits",
    'tile.showAll': "Afficher les {n} éléments",
    'tile.showLess': "Afficher moins",
    'tile.package': "Paquet",
    'tile.parts': "Le paquet contient {n} éléments",
    'tile.none': "Aucune prestation ne correspond à ce choix.",
    'tile.scroll': "Afficher plus",
    'page.back': "Retour au catalogue",
    'page.title': "Commander",
    'page.summary': "Commande pour",
    'page.scope': "Étendue des prestations",
    'page.details': "Spécification",
    'page.included': "Toujours inclus",
    'page.options': "Disponible en option",
    'page.approval': "Approbation",
    'page.more': "Informations complémentaires",
    'page.form': "Vous ajoutez les options dans le panier, où vous saisissez aussi les détails de la commande.",
    'page.favourite': "Favori",
    'portal.title': 'Shop',
    'portal.catalog': 'Catalogue',
    'portal.orders': 'Mes commandes',
    'portal.loading': 'Chargement de la boutique …',
    'portal.none': 'Aucun catalogue ne vous est attribué.',
    'portal.none.hint': 'Adressez-vous au service qui a créé votre accès.',
    'portal.empty': 'Ce catalogue ne propose actuellement rien.',
    'portal.includes': 'Inclus',
    'portal.options': 'Également disponible',
    'portal.order': 'Commander',
    'portal.ordering': 'Commande en cours …',
    'portal.placed': 'Commandé le',
    'portal.approval': 'Approbation nécessaire',
    'portal.back': 'Retour à atlas',
    'portal.held': 'Vous avez déjà',
    'portal.held.since': 'depuis',
    'portal.blockedBy': 'En attente de',
    'portal.reason': 'Motif',
    'portal.retry': 'Réessayer',
    'portal.failed': 'Cela n’a pas fonctionné.',
    'portal.cancel': 'Annuler',
    'portal.cancelling': 'Annulation en cours …',
    'order.cancelled': 'Annulée',
    'status.cancelled': 'Annulée',
    'portal.return': 'Restituer',
    'portal.returning': 'Restitution en cours …',
    'status.returning': 'Restitution en cours',
    'status.returned': 'Restituée',
    'portal.return.sure': 'Restituer réellement cette prestation ? L’accès sera retiré.',
    'status.returnFailed': 'Échec de la restitution',
    'status.pending': 'En attente',
    'status.running': 'En cours',
    'status.done': 'Terminé',
    'status.skipped': 'Déjà attribué',
    'status.failed': 'Incident',
    'status.rejected': 'Refusé',
    'status.abandoned': 'Abandonné',
    'status.blocked': 'Bloqué',
    'order.running': 'En traitement',
    'proc.open': 'Voir le processus',
    'position.named': '{label} « {name} »',
    'proc.none.order': 'Aucune instance de processus en cours ne correspond à cette commande : soit aucune n’a encore été lancée, soit elle est déjà terminée, soit la conservation l’a supprimée.',
    'proc.archived': 'Le processus de cette commande ne figure plus que dans le journal d’événements externalisé. Ce serveur ne le possède plus et ne peut pas l’afficher.',
    'proc.asking': 'Interrogation en cours …',
    'proc.slow': 'Le serveur n’a pas répondu à temps à la recherche du processus. La commande elle-même n’est pas concernée ; veuillez réessayer plus tard.',
    'task.by.fixed': 'Approbation par',
    'task.by.role': 'Approbation par le groupe',
    'task.by.superior': 'Approbation par le supérieur hiérarchique',
    'task.waits.person': 'en attente de',
    'task.waits.group': 'en attente du groupe',
    'task.open': 'ouverte à tous',
    'task.due': 'échéance',
    'task.work': 'Traiter',
    'task.complete': 'Terminer',
    'task.completing': 'Fin en cours …',
    'task.noForm': 'Cette tâche ne demande rien. La terminer la signale comme accomplie.',
    'task.formFailed': 'Le formulaire de cette tâche n’a pas pu être chargé.',
    'task.truncated': 'Toutes les tâches ouvertes n’ont pas pu être lues. Des commandes dans lesquelles vous détenez une tâche peuvent manquer ici.',
    'task.held': 'à traiter',
    'step.back': 'Retour',
    'step.to': 'Vers',
    'order.completed': 'Terminée',
    'order.partial': 'Partiellement exécutée',
    'order.unfulfilled': 'Non exécutée',
    'nav.catalog': 'Catalogue',
    'nav.services': 'Mes prestations',
    'nav.team': 'Mon équipe',
    'nav.org': 'Organisation',
    'report.from': 'Commandé dès le',
    'report.to': 'Commandé jusqu’au',
    'report.show': 'Afficher',
    'report.loading': 'Calcul du rapport …',
    'report.failed': 'Le rapport n’a pas pu être lu.',
    'report.notice': 'Ce rapport nomme des personnes. Chaque consultation est enregistrée.',
    'report.csvHeld': 'Prestations en CSV',
    'report.csvPositions': 'Positions en CSV',
    'report.catalog': 'Catalogue',
    'report.kpi.people': 'Personnes',
    'report.kpi.held': 'Prestations actives',
    'report.kpi.ordered': 'Positions commandées',
    'report.kpi.met': 'Délai respecté',
    'report.kpi.overdue': 'En retard',
    'report.people': 'Personnes et leurs prestations',
    'report.positions': 'Positions de la période',
    'report.none': 'Aucune position dans cette période.',
    'report.col.person': 'Personne',
    'report.col.held': 'Prestations',
    'report.col.ordered': 'Commandé',
    'report.col.open': 'Ouvert',
    'report.col.overdue': 'En retard',
    'report.col.date': 'Commandé le',
    'report.col.product': 'Prestation',
    'report.col.level': 'Niveau de service',
    'report.col.lead': 'Jours ouvrables',
    'report.col.verdict': 'État',
    'verdict.met': 'respecté',
    'verdict.missed': 'manqué',
    'verdict.overdue': 'en retard',
    'verdict.open': 'ouvert',
    'verdict.awaitingApproval': 'en attente d’approbation',
    'verdict.failed': 'échoué',
    'verdict.noPromise': 'sans niveau de service',
    'verdict.unmeasured': 'non mesurable',
    'nav.help': 'Aide',
    'col.category': 'Catégorie',
    'col.group': 'Groupe de produits',
    'group.all': 'Tous les groupes',
    'group.none': 'Sans groupe',
    'col.offering': 'Prestation',
    'col.options': 'En option',
    'col.service': 'Service',
    'act.back': '< retour',
    'act.discard': 'Supprimer la commande',
    'act.toBasket': 'Ajouter au panier >',
    'ref.mark': 'Portail externe',
    'ref.open': 'Vers le portail',
    'ref.note': 'S’obtient sur un autre portail et ne se commande pas ici. Le lien ouvre le portail dans une nouvelle fenêtre.',
    'ref.newTab': 's’ouvre dans un nouvel onglet',
    'act.place': 'commander >',
    'act.cancelLines': 'Résilier la ou les prestations',
    'act.changeLine': 'Modifier la prestation',
    'basket.title': 'Panier',
    'basket.empty': 'Le panier est vide.',
    'basket.count': 'Dans le panier',
    'for.order': 'Commander pour :',
    'for.approve': 'Approuver pour :',
    'for.search': 'Rechercher une personne',
    'for.self': 'moi-même',
    'for.hits': 'personnes',
    'for.none': 'Personne de ce nom. Un identifiant, un nom d’utilisateur ou une adresse électronique fonctionne aussi.',
    'for.clear': 'Commander à nouveau pour moi-même',
    'cfg.title': 'Informations sur cette prestation',
    'cfg.loading': 'Chargement du formulaire …',
    'cfg.failed': 'Ce formulaire ne peut pas être chargé. La commande reste possible ; les informations manqueront.',
    'cfg.taken': 'Un nom de ce formulaire est déjà pris. Veuillez en choisir un autre.',
    'avail.checking': '{label} : vérification de « {value} » …',
    'avail.free': '{label} : « {value} » est encore libre.',
    'avail.taken': '{label} : « {value} » est déjà pris. Veuillez choisir un autre nom.',
    'avail.invalid': '{label} : {message}',
    'avail.unknown': '{label} : impossible de vérifier pour l’instant si « {value} » est libre. La commande reste possible ; la mise à disposition le vérifie à nouveau.',
    'cfg.invalid': 'Certaines informations sont incomplètes. Veuillez les corriger avant de commander.',
    'line.withdraw': 'Retirer cette position',
    'line.withdrawing': 'Retrait en cours …',
    'line.details': 'Modifier les informations',
    'line.save': 'Enregistrer les informations',
    'line.saving': 'Enregistrement en cours …',
    'line.close': 'Annuler',
    'line.amended': 'Corrigé',
    'line.amendedFrom': 'auparavant',
    'action.sure': 'Demander vraiment :',
    'action.send': 'Envoyer',
    'action.sending': 'Envoi …',
    'action.sent': 'Demandé :',
    'action.change': 'Modifier',
    'action.gone': 'Plus aucun événement possible',
    'info.price': 'Coût',
    'price.none': 'Le catalogue n’indique aucun coût.',
    'cat.none': 'Sans catégorie',
    'noid.title': 'Commander exige une identité.',
    'noid.hint': 'Une commande appartient à quelqu’un. Sans connexion, il n’y a personne à qui elle appartienne ni personne à informer. Le catalogue est ici pour être consulté ; pour commander, démarrez le serveur avec --auth.',
    'cat.all': 'Toutes',
    'tbl.person': 'Personne',
    'note.included': 'Toujours inclus — ne peut pas être désélectionné.',
    'note.missingPart': 'Plus détenu — le recommander séparément.',
    'window.later': 'Commandable à partir du',
    'window.over': 'Plus commandable depuis le',
    'window.until': 'Commandable jusqu’au',
    'variant.label': 'Variante',
    'variant.many': 'Plusieurs variantes sont possibles — chaque case cochée est une position distincte.',
    'variant.one': 'Choisissez exactement une variante.',
    'variant.missing': 'Choisissez une variante pour chaque position avant de commander.',
    'info.title': 'Informations sur le service',
    'info.close': 'Fermer',
    'factsheet.offering': 'Description de la prestation',
    'factsheet.included': 'Services inclus',
    'factsheet.optional': 'Services optionnels',
    'factsheet.noDescription': 'Aucune description saisie.',
    'factsheet.copy': 'Copier',
    'factsheet.copied': 'Copié dans le presse-papiers.',
    'factsheet.copyFailed': 'La copie a échoué ; veuillez sélectionner le texte et le copier.',
    'factsheet.print': 'Imprimer',
    'info.id': 'Identifiant',
    'factsheet.version': 'Version',
    'info.approval': 'Approbation',
    'info.none': 'aucune',
    'info.repeatable': 'Peut être détenu plusieurs fois',
    'info.yes': 'oui',
    'info.no': 'non',
    'services.none': 'Vous ne détenez actuellement aucune prestation.',
    'services.notHeld': 'Non détenu',
    'services.held': 'Disponible',
    'services.ready': 'Prête',
    'services.progress': 'En cours : {done} sur {total} prêts',
    'services.col.service': 'Prestation',
    'services.col.qty': 'Quantité',
    'services.col.since': 'Depuis',
    'services.col.order': 'Commande',
    'services.count': '{n} disponible(s)',
    'services.building': '{n} en cours de mise en place',
    'services.part.goneSince': 'plus disponible aujourd’hui',
    'services.incomplete': 'Incomplète : {done} sur {total} disponibles',
    'services.phase.incomplete': 'Incomplète',
    'services.parts': 'Composants',
    'services.part.held': 'Disponible',
    'services.part.gone': 'Plus disponible',
    'services.part.notHeld': 'Non détenu',
    'services.part.notChosen': 'Non choisi',
    'services.part.included': 'inclus',
    'services.part.option': 'option',
    'services.orders': 'Commandes',
    'services.olderOrders': 'Afficher les commandes antérieures ({n})',
    'services.olderHide': 'Masquer les commandes antérieures',
    'services.since': 'depuis le {n}',
    'link.copy': 'Copier le lien',
    'link.copied': 'Lien copié.',
    'link.copyFailed': 'Le lien n’a pas pu être copié.',
    'services.who': 'Pour qui',
    'services.who.me': 'Pour moi',
    'services.who.others': 'Pour d’autres',
    'services.who.all': 'Pour tous',
    'services.phase': 'Statut',
    'services.phase.all': 'Tous les statuts',
    'services.phase.ready': 'Prête',
    'services.phase.building': 'En cours de mise en place',
    'services.phase.task': 'Tâche ouverte',
    'services.phase.ended': 'Terminée',
    'services.find': 'Rechercher une prestation, une personne ou une commande',
    'services.noMatch': 'Aucune prestation ne correspond au filtre.',
    'services.for': 'Pour',
    'services.taskOpen': 'Tâche ouverte',
    'services.actions': 'Événements possibles',
    'services.noOrder': 'La commande de cette prestation n’est plus conservée.',
    'services.col.detail': 'Détails',
    'services.tasksHidden': '{n} prestation(s) hors du filtre attendent une tâche de votre part.',
    'services.showTasks': 'Afficher',
    'fav.mark': 'Ajouter aux favoris',
    'act.add': 'Mettre dans le panier',
    'act.remove': 'Retirer du panier',
    'fav.clear': 'Retirer des favoris',
    'fav.only': 'Favoris uniquement',
    'fav.none': 'Vous n’avez rien mis en favori.',
    'fav.unresolved': 'Favoris que ce catalogue ne propose pas',
    'fav.full': 'Cela dépasse le nombre de favoris qu’un compte peut garder. Retirez-en un avant d’en ajouter un autre.',
    'find.label': 'Rechercher une prestation',
    'find.hint': 'Nom, abréviation ou usage prévu',
    'find.none': 'Aucune prestation ne correspond à la recherche.',
    'find.hits': 'résultats',
    'find.clear': 'Réinitialiser la recherche',
    'find.where': 'dans',
    'signin.title': 'Veuillez vous connecter',
    'signin.hint': 'Ce shop vous montre le catalogue qui vous est attribué ainsi que vos propres commandes. Pour cela, il doit savoir qui vous êtes.',
    'signin.user': 'Nom d’utilisateur',
    'signin.password': 'Mot de passe',
    'signin.submit': 'Se connecter',
    'signin.busy': 'Connexion en cours …',
    'signin.wrong': 'Ce nom d’utilisateur ou ce mot de passe n’est pas correct.',
    'signin.throttled': 'Trop de tentatives — le mot de passe n’a même pas été vérifié. Patientez quelques minutes, puis réessayez.',
    'signin.failed': 'La connexion n’a pas pu aboutir. Réessayez ou adressez-vous au service qui a créé votre accès.',
    'signin.expired': 'Votre session a expiré. Veuillez vous reconnecter.',
    'signin.sso': 'Se connecter avec',
    'signin.ssoFailed': 'La connexion via votre fournisseur d’identité n’a pas fonctionné. Réessayez ou adressez-vous au service qui a créé votre accès.',
    'signin.or': 'ou avec un nom d’utilisateur et un mot de passe',
    'signin.register': 'Pas encore de compte ?',
    'signin.registerLink': 'S’inscrire',
    'signin.forgot': 'Mot de passe oublié ?',
  },
  // Italiano, per i cataloghi tenuti in italiano. Forma di cortesia ovunque, come
  // nelle altre lingue.
  it: {
    'tile.find': "Come possiamo aiutarla?",
    'tile.categories': "Tutte le categorie",
    'tile.groups': "Tutti i gruppi di prodotti",
    'tile.showAll': "Mostra tutti i {n} elementi",
    'tile.showLess': "Mostra meno",
    'tile.package': "Pacchetto",
    'tile.parts': "Il pacchetto contiene {n} elementi",
    'tile.none': "Nessuna prestazione corrisponde a questa scelta.",
    'tile.scroll': "Mostra altri",
    'page.back': "Torna al catalogo",
    'page.title': "Ordinare",
    'page.summary': "Ordine per",
    'page.scope': "Ambito del servizio",
    'page.details': "Specifica",
    'page.included': "Sempre incluso",
    'page.options': "Disponibile come opzione",
    'page.approval': "Approvazione",
    'page.more': "Informazioni aggiuntive",
    'page.form': "Le opzioni si aggiungono nel carrello, dove si inseriscono anche i dettagli dell’ordine.",
    'page.favourite': "Preferito",
    'portal.title': 'Shop',
    'portal.catalog': 'Catalogo',
    'portal.orders': 'I miei ordini',
    'portal.loading': 'Caricamento del negozio …',
    'portal.none': 'Non le è assegnato alcun catalogo.',
    'portal.none.hint': 'Si rivolga al servizio che ha creato il suo accesso.',
    'portal.empty': 'Questo catalogo al momento non offre nulla.',
    'portal.includes': 'Incluso',
    'portal.options': 'Disponibile anche',
    'portal.order': 'Ordinare',
    'portal.ordering': 'Ordine in corso …',
    'portal.placed': 'Ordinato il',
    'portal.approval': 'Richiede approvazione',
    'portal.back': 'Ritorno ad atlas',
    'portal.held': 'Dispone già di',
    'portal.held.since': 'dal',
    'portal.blockedBy': 'In attesa di',
    'portal.reason': 'Motivo',
    'portal.retry': 'Riprovare',
    'portal.failed': 'Non ha funzionato.',
    'portal.cancel': 'Annullare',
    'portal.cancelling': 'Annullamento in corso …',
    'order.cancelled': 'Annullato',
    'status.cancelled': 'Annullato',
    'portal.return': 'Restituire',
    'portal.returning': 'Restituzione in corso …',
    'status.returning': 'Restituzione in corso',
    'status.returned': 'Restituito',
    'portal.return.sure': 'Restituire davvero questa prestazione? L’accesso verrà revocato.',
    'status.returnFailed': 'Restituzione non riuscita',
    'status.pending': 'In attesa',
    'status.running': 'In corso',
    'status.done': 'Concluso',
    'status.skipped': 'Già disponibile',
    'status.failed': 'Guasto',
    'status.rejected': 'Rifiutato',
    'status.abandoned': 'Abbandonato',
    'status.blocked': 'Bloccato',
    'order.running': 'In lavorazione',
    'proc.open': 'Visualizzare il processo',
    'position.named': '{label} «{name}»',
    'proc.none.order': 'Per questo ordine non risulta alcuna istanza di processo in corso: o non ne è ancora stata avviata una, o è già terminata, oppure la conservazione l’ha rimossa.',
    'proc.archived': 'Il processo di questo ordine si trova ormai solo nel registro eventi esternalizzato. Questo server non lo possiede più e non può mostrarlo.',
    'proc.asking': 'Interrogazione in corso …',
    'proc.slow': 'Il server non ha risposto in tempo alla ricerca del processo. L’ordine stesso non ne è interessato; riprovare più tardi.',
    'task.by.fixed': 'Approvazione di',
    'task.by.role': 'Approvazione del gruppo',
    'task.by.superior': 'Approvazione del superiore',
    'task.waits.person': 'in attesa di',
    'task.waits.group': 'in attesa del gruppo',
    'task.open': 'aperta a tutti',
    'task.due': 'scadenza',
    'task.work': 'Gestire',
    'task.complete': 'Completare',
    'task.completing': 'Completamento in corso …',
    'task.noForm': 'Questa attività non chiede nulla. Completarla la segnala come svolta.',
    'task.formFailed': 'Non è stato possibile caricare il modulo di questa attività.',
    'task.truncated': 'Non è stato possibile leggere tutte le attività aperte. Gli ordini in cui lei detiene un’attività potrebbero mancare qui.',
    'task.held': 'da gestire',
    'step.back': 'Indietro',
    'step.to': 'Verso',
    'order.completed': 'Concluso',
    'order.partial': 'Parzialmente evaso',
    'order.unfulfilled': 'Non evaso',
    'nav.catalog': 'Catalogo',
    'nav.services': 'Le mie prestazioni',
    'nav.team': 'Il mio team',
    'nav.org': 'Organizzazione',
    'report.from': 'Ordinato dal',
    'report.to': 'Ordinato fino al',
    'report.show': 'Mostra',
    'report.loading': 'Calcolo del rapporto …',
    'report.failed': 'Il rapporto non ha potuto essere letto.',
    'report.notice': 'Questo rapporto nomina persone. Ogni consultazione viene registrata.',
    'report.csvHeld': 'Prestazioni in CSV',
    'report.csvPositions': 'Posizioni in CSV',
    'report.catalog': 'Catalogo',
    'report.kpi.people': 'Persone',
    'report.kpi.held': 'Prestazioni attive',
    'report.kpi.ordered': 'Posizioni ordinate',
    'report.kpi.met': 'Termine rispettato',
    'report.kpi.overdue': 'In ritardo',
    'report.people': 'Persone e loro prestazioni',
    'report.positions': 'Posizioni del periodo',
    'report.none': 'Nessuna posizione in questo periodo.',
    'report.col.person': 'Persona',
    'report.col.held': 'Prestazioni',
    'report.col.ordered': 'Ordinato',
    'report.col.open': 'Aperto',
    'report.col.overdue': 'In ritardo',
    'report.col.date': 'Ordinato il',
    'report.col.product': 'Prestazione',
    'report.col.level': 'Livello di servizio',
    'report.col.lead': 'Giorni lavorativi',
    'report.col.verdict': 'Stato',
    'verdict.met': 'rispettato',
    'verdict.missed': 'mancato',
    'verdict.overdue': 'in ritardo',
    'verdict.open': 'aperto',
    'verdict.awaitingApproval': 'in attesa di approvazione',
    'verdict.failed': 'fallito',
    'verdict.noPromise': 'senza livello di servizio',
    'verdict.unmeasured': 'non misurabile',
    'nav.help': 'Aiuto',
    'col.category': 'Categoria',
    'col.group': 'Gruppo di prodotti',
    'group.all': 'Tutti i gruppi',
    'group.none': 'Senza gruppo',
    'col.offering': 'Prestazione',
    'col.options': 'Opzionale',
    'col.service': 'Servizio',
    'act.back': '< indietro',
    'act.discard': 'Eliminare l’ordine',
    'act.toBasket': 'Aggiungere al carrello >',
    'ref.mark': 'Portale esterno',
    'ref.open': 'Al portale',
    'ref.note': 'Si ottiene in un altro portale e non si ordina qui. Il link apre il portale in una nuova finestra.',
    'ref.newTab': 'si apre in una nuova scheda',
    'act.place': 'ordinare >',
    'act.cancelLines': 'Disdire la o le prestazioni',
    'act.changeLine': 'Modificare la prestazione',
    'basket.title': 'Carrello',
    'basket.empty': 'Il carrello è vuoto.',
    'basket.count': 'Nel carrello',
    'for.order': 'Ordinare per:',
    'for.approve': 'Approvare per:',
    'for.search': 'Cercare una persona',
    'for.self': 'me stesso',
    'for.hits': 'persone',
    'for.none': 'Nessuno con questo nome. Funziona anche un identificativo, un nome utente o un indirizzo di posta elettronica.',
    'for.clear': 'Ordinare di nuovo per me stesso',
    'cfg.title': 'Indicazioni su questa prestazione',
    'cfg.loading': 'Caricamento del modulo …',
    'cfg.failed': 'Questo modulo non può essere caricato. È comunque possibile ordinare; le indicazioni mancheranno.',
    'cfg.taken': 'Un nome di questo modulo è già in uso. Sceglierne un altro.',
    'avail.checking': '{label}: verifica di «{value}» …',
    'avail.free': '{label}: «{value}» è ancora libero.',
    'avail.taken': '{label}: «{value}» è già in uso. Scegliere un altro nome.',
    'avail.invalid': '{label}: {message}',
    'avail.unknown': '{label}: al momento non è possibile verificare se «{value}» è libero. È comunque possibile ordinare; la fornitura lo verifica di nuovo.',
    'cfg.invalid': 'Alcune indicazioni non sono complete. La preghiamo di correggerle prima di ordinare.',
    'line.withdraw': 'Ritirare questa posizione',
    'line.withdrawing': 'Ritiro in corso …',
    'line.details': 'Modificare le indicazioni',
    'line.save': 'Salvare le indicazioni',
    'line.saving': 'Salvataggio in corso …',
    'line.close': 'Annullare',
    'line.amended': 'Corretto',
    'line.amendedFrom': 'prima',
    'action.sure': 'Richiedere davvero:',
    'action.send': 'Inviare',
    'action.sending': 'Invio …',
    'action.sent': 'Richiesto:',
    'action.change': 'Modificare',
    'action.gone': 'Nessun evento più possibile',
    'info.price': 'Costo',
    'price.none': 'Il catalogo non indica alcun costo.',
    'cat.none': 'Senza categoria',
    'noid.title': 'Per ordinare occorre essere qualcuno.',
    'noid.hint': 'Un ordine appartiene a qualcuno. Senza accesso non c’è nessuno a cui appartenga né nessuno da informare. Il catalogo è qui per essere consultato; per ordinare, avviare il server con --auth.',
    'cat.all': 'Tutte',
    'tbl.person': 'Persona',
    'note.included': 'Sempre incluso — non deselezionabile.',
    'note.missingPart': 'Non più detenuto — riordinarlo singolarmente.',
    'window.later': 'Ordinabile dal',
    'window.over': 'Non più ordinabile dal',
    'window.until': 'Ordinabile fino al',
    'variant.label': 'Variante',
    'variant.many': 'Sono possibili più varianti — ogni casella selezionata è una posizione a sé.',
    'variant.one': 'Scegliere esattamente una variante.',
    'variant.missing': 'Scegliere una variante per ogni posizione prima di ordinare.',
    'info.title': 'Indicazioni sul servizio',
    'info.close': 'Chiudi',
    'factsheet.offering': 'Descrizione della prestazione',
    'factsheet.included': 'Servizi inclusi',
    'factsheet.optional': 'Servizi opzionali',
    'factsheet.noDescription': 'Nessuna descrizione registrata.',
    'factsheet.copy': 'Copia',
    'factsheet.copied': 'Copiato negli appunti.',
    'factsheet.copyFailed': 'La copia non è riuscita; selezionare il testo e copiarlo.',
    'factsheet.print': 'Stampa',
    'info.id': 'Identificativo',
    'factsheet.version': 'Versione',
    'info.approval': 'Approvazione',
    'info.none': 'nessuna',
    'info.repeatable': 'Può essere detenuto più volte',
    'info.yes': 'sì',
    'info.no': 'no',
    'services.none': 'Al momento non detiene alcuna prestazione.',
    'services.notHeld': 'Non detenuto',
    'services.held': 'Disponibile',
    'services.ready': 'Pronta',
    'services.progress': 'In allestimento: {done} di {total} pronti',
    'services.col.service': 'Prestazione',
    'services.col.qty': 'Quantità',
    'services.col.since': 'Dal',
    'services.col.order': 'Ordine',
    'services.count': '{n} disponibili',
    'services.building': '{n} in allestimento',
    'services.part.goneSince': 'non più disponibile ora',
    'services.incomplete': 'Incompleta: {done} di {total} disponibili',
    'services.phase.incomplete': 'Incompleta',
    'services.parts': 'Componenti',
    'services.part.held': 'Disponibile',
    'services.part.gone': 'Non più disponibile',
    'services.part.notHeld': 'Non ottenuto',
    'services.part.notChosen': 'Non scelto',
    'services.part.included': 'incluso',
    'services.part.option': 'opzione',
    'services.orders': 'Ordini',
    'services.olderOrders': 'Mostra ordini precedenti ({n})',
    'services.olderHide': 'Nascondi ordini precedenti',
    'services.since': 'dal {n}',
    'link.copy': 'Copia link',
    'link.copied': 'Link copiato.',
    'link.copyFailed': 'Non è stato possibile copiare il link.',
    'services.who': 'Per chi',
    'services.who.me': 'Per me',
    'services.who.others': 'Per altri',
    'services.who.all': 'Per tutti',
    'services.phase': 'Stato',
    'services.phase.all': 'Tutti gli stati',
    'services.phase.ready': 'Pronta',
    'services.phase.building': 'In allestimento',
    'services.phase.task': 'Compito aperto',
    'services.phase.ended': 'Terminata',
    'services.find': 'Cerca prestazione, persona o ordine',
    'services.noMatch': 'Nessuna prestazione corrisponde al filtro.',
    'services.for': 'Per',
    'services.taskOpen': 'Compito aperto',
    'services.actions': 'Eventi possibili',
    'services.noOrder': 'L’ordine di questa prestazione non è più conservato.',
    'services.col.detail': 'Dettagli',
    'services.tasksHidden': '{n} prestazione/i fuori dal filtro attendono un suo compito.',
    'services.showTasks': 'Mostra',
    'fav.mark': 'Aggiungere ai preferiti',
    'act.add': 'Mettere nel carrello',
    'act.remove': 'Togliere dal carrello',
    'fav.clear': 'Rimuovere dai preferiti',
    'fav.only': 'Solo preferiti',
    'fav.none': 'Non ha contrassegnato nulla come preferito.',
    'fav.unresolved': 'Preferiti che questo catalogo non offre',
    'fav.full': 'Sono più preferiti di quanti un conto possa conservarne. Ne rimuova uno prima di aggiungerne un altro.',
    'find.label': 'Cercare una prestazione',
    'find.hint': 'Nome, abbreviazione o a che cosa le serve',
    'find.none': 'Nessuna prestazione corrisponde alla ricerca.',
    'find.hits': 'risultati',
    'find.clear': 'Azzerare la ricerca',
    'find.where': 'in',
    'signin.title': 'Si prega di accedere',
    'signin.hint': 'Questo shop le mostra il catalogo che le è assegnato e i suoi ordini. Per farlo deve sapere chi è lei.',
    'signin.user': 'Nome utente',
    'signin.password': 'Password',
    'signin.submit': 'Accedere',
    'signin.busy': 'Accesso in corso …',
    'signin.wrong': 'Il nome utente o la password non sono corretti.',
    'signin.throttled': 'Troppi tentativi — la password non è stata nemmeno verificata. Attenda alcuni minuti e riprovi.',
    'signin.failed': 'L’accesso non è andato a buon fine. Riprovi oppure si rivolga al servizio che ha creato il suo accesso.',
    'signin.expired': 'La sua sessione è scaduta. Si prega di accedere di nuovo.',
    'signin.sso': 'Accedere con',
    'signin.ssoFailed': 'L’accesso tramite il suo fornitore di identità non ha funzionato. Riprovi oppure si rivolga al servizio che ha creato il suo accesso.',
    'signin.or': 'oppure con nome utente e password',
    'signin.register': 'Non ha ancora un conto?',
    'signin.registerLink': 'Registrarsi',
    'signin.forgot': 'Password dimenticata?',
  },
};

// The locale, from the browser and narrowed to what the page offers.
//
// The record puts a signed-in visitor's choice on their account rather than in
// this browser, because they arrive from a phone and a desktop. That endpoint
// does not exist yet, so the choice is remembered here in the meantime — which
// is the one place this page knowingly falls short of its own record.
function pickLocale() {
  const url = new URLSearchParams(location.search).get('lang');
  const stored = (() => { try { return localStorage.getItem('portal.lang'); } catch { return null; } })();
  for (const want of [url, stored, ...(navigator.languages || [navigator.language || ''])]) {
    if (!want) continue;
    const base = String(want).toLowerCase().split('-')[0];
    if (STRINGS[base]) return base;
  }
  return 'de';
}

let locale = pickLocale();

// t renders a key. A key with no string shows as itself — in this page that can
// only happen if the completeness test was removed, and looking broken in review
// is better than guessing at a language nobody chose.
function t(key) {
  // By the tag and then by its language, so a locale of `de-CH` renders the German
  // catalogue. offeredLocales only ever hands out a tag whose language this page
  // has strings for, so this never falls past the second step — which is what
  // keeps ADR-0313's condition true: every string exists in every locale offered.
  const own = STRINGS[locale] || STRINGS[baseOf(locale)] || {};
  return own[key] || key;
}

// offeredLocales is what the language switch offers
// (ADR-0415).
//
// **The languages this catalogue is kept in**, rather than the two this page
// happens to be translated into. A catalogue kept only in German used to show an
// EN button that turned the furniture English and left every product name German
// — a half-translated screen offered by the page itself, which is the thing
// ADR-0267 refuses to do by guessing and ADR-0313 sets the condition for.
//
// Narrowed to the languages this page can render, and that narrowing is the whole
// of ADR-0313 applied here: a catalogue may be kept in French, and until the
// furniture is French too, offering an FR button would land somebody on exactly
// the half-translated screen that record forbids. The French product names are
// stored and reachable through the fallback; what is not offered is a button that
// promises a French shop.
//
// Before there is a catalogue — the sign-in screen, or a visitor who is nobody's
// audience — it is this page's own languages, because the switch has to be
// reachable before the sign-in and there is nothing else to go on.
function offeredLocales() {
  const kept = ((state.catalog || {}).languages || []).filter((l) => STRINGS[baseOf(l)]);
  return kept.length ? kept : Object.keys(STRINGS);
}

// settleLocale moves the chosen language onto one the catalogue is actually kept
// in, once that is known.
//
// The choice is made before the catalogue is read — from the address, from this
// browser, or from the visitor's own list — so it is a language and not yet one
// of this catalogue's tags. A reader who chose English meets a catalogue kept in
// `en-EN` and should be reading it, not falling through to whatever came first.
//
// Same language first, then the catalogue's own first language. It never widens a
// choice: a reader who chose English and meets a German-only catalogue gets
// German, because there is no English here to give them.
function settleLocale() {
  const offered = offeredLocales();
  if (offered.includes(locale)) return;
  locale = offered.find((l) => baseOf(l) === baseOf(locale)) || offered[0];
}

function setLocale(next) {
  locale = next;
  try { localStorage.setItem('portal.lang', next); } catch { /* private window */ }
  render();
}

// baseOf is the language a tag is in: `de-CH` is German, `zh-Hans` is Chinese,
// and a bare `de` is its own base.
//
// The same reduction pickLocale does to the browser's list, and the two have to
// agree — that is the whole point of it being one function's worth of rule
// written twice rather than two rules.
function baseOf(tag) {
  return String(tag).toLowerCase().split('-')[0];
}

// pickText is the entry one language selects out of a map keyed by language tags.
//
// **By the language and not by the whole tag**, which is the correction. This page
// narrows a browser's language to its base, because its own words live in a
// message catalogue keyed that way; a product's texts are keyed by whatever the
// CATALOGUE declares, and `de-DE`, `en-GB` and `pt-BR` are all correct and all
// invisible to a lookup for `de`, `en`, `pt`. A catalogue kept in `de-DE; en-EN`
// would otherwise store every name under a key nothing here ever asks for, fall
// through to the first value it had, and show one word in both languages — the
// defect ADR-0413 was written about, arrived at down a different road.
//
// The exact tag wins over a regional one. A catalogue carrying both `de` and
// `de-CH` means the two deliberately, and answering with whichever the release
// happened to list first would be a coin toss. Between two regionals of the same
// language it IS the listed order, which is the release's own and therefore
// stable — worth knowing rather than worth preventing.
//
// A key that is present and blank is not an answer, for the reason it is not one
// in descriptionOf: it is the shape a cleared box leaves behind.
function pickText(texts, base) {
  const said = (v) => typeof v === 'string' && v.trim() !== '';
  if (said(texts[base])) return texts[base];
  for (const tag of Object.keys(texts)) {
    if (said(texts[tag]) && baseOf(tag) === base) return texts[tag];
  }
  return '';
}

// textOf reads a catalogue item's name in the current locale, falling back to
// whatever the catalogue has. A product is named by its catalogue, not by this
// page, so there is no key to look up and no way to be complete about it.
function textOf(texts, fallback) {
  if (!texts) return fallback;
  return pickText(texts, locale) || pickText(texts, 'de') || pickText(texts, 'en')
    || Object.values(texts).find((t) => typeof t === 'string' && t.trim() !== '')
    || fallback;
}

// The product's description, in the language this page is being read in where the
// catalogue has one and in whatever it does have otherwise.
//
// The fall-through was deliberately absent, on the reasoning that publishing
// refuses a product described in one declared language and not another — so a
// missing description could only be a state the release already rejects, and
// falling back would quietly undo the rule.
//
// That reasoning was wrong, and it hid descriptions rather than surfacing gaps.
// The two language lists are not the same list. Publishing demands a description
// in every language the *catalogue* declares; this page is read in one of its
// *own* locales, taken from the browser and narrowed to what it is translated
// into. A catalogue offered in German and French is complete by the publish rule
// and had nothing at all to say to a reader whose browser is English: two
// descriptions stored, neither shown, and no rule anywhere had been broken.
//
// So the locale is asked for first and the rest are reached after it. A paragraph
// in a language somebody does not read is worse than one they do — which is what
// the order encodes — and better than the blank the strict read gave them.
//
// A key that is present and blank is not an answer. That is the shape a
// half-filled form leaves behind, and taken as one it would end the search before
// the language that does say something.
function descriptionOf(item) {
  const d = (item || {}).descriptions;
  if (!d) return '';
  // Through pickText for each step, so a catalogue kept in `de-DE` is reached by
  // a reader on `de` — the same correction the name above carries.
  for (const text of [pickText(d, locale), pickText(d, 'de'), pickText(d, 'en'),
    ...Object.values(d)]) {
    if (typeof text === 'string' && text.trim() !== '') return text.trim();
  }
  return '';
}

// richOf is a product's description as its content source lays it out —
// headings, lists, tables, panels, images, embedded items (ADR-0491, amended
// 2026-10-28) — in the reader's language, falling back as descriptionOf does; or
// null where the release carries none, and the plain description is shown instead.
//
// It reads what the release listing hands the shop and the server decides the
// rest: a quarantined product, a copy older than a lifted quarantine and a stale
// recheck arrive with no layout at all, exactly as they arrive with no
// description. Protected passages never reach the shop either way — the server
// removed them before it stored anything.
function richOf(item) {
  const r = (item || {}).rich;
  if (!r) return null;
  for (const blocks of [pickText(r, locale), pickText(r, 'de'), pickText(r, 'en'), ...Object.values(r)]) {
    if (Array.isArray(blocks) && blocks.length) return blocks;
  }
  return null;
}

const RICH_ALIGNS = ['left', 'center', 'right', 'justify'];

// richBlocks draws a rich description. Every block is data and every word a text
// node: nothing a wiki author writes becomes markup, script or style here. An image
// is the copy Atlas holds, served behind the product's own gate — the shop never
// asks the wiki for anything.
function richBlocks(itemId, blocks, depth = 0) {
  const out = [];
  let list = null;
  const heading = (level, text) =>
    el(['h4', 'h5', 'h6'][Math.min(Math.max(level || 1, 1), 3) - 1], { class: 'rich-h' }, text);
  for (const b of blocks || []) {
    if (b.kind === 'bullet' || b.kind === 'ordered') {
      const tag = b.kind === 'ordered' ? 'ol' : 'ul';
      if (!list || list.tagName.toLowerCase() !== tag) {
        list = el(tag, { class: 'rich-list' });
        out.push(list);
      }
      list.append(el('li', { class: b.checked ? 'rich-done' : null }, b.text || ''));
      continue;
    }
    list = null;
    const align = RICH_ALIGNS.includes(b.align) ? `text-align:${b.align}` : null;
    switch (b.kind) {
      case 'heading':
        out.push(heading(b.level, b.text));
        break;
      case 'paragraph':
        out.push(el('p', { class: 'rich-p', style: align }, b.text || ''));
        break;
      case 'quote':
        out.push(el('blockquote', { class: 'rich-quote', style: align }, b.text || ''));
        break;
      case 'code':
        out.push(el('pre', { class: 'rich-code' }, el('code', {}, b.text || '')));
        break;
      case 'panel':
        out.push(el('div', { class: `rich-panel tone-${/^[a-z]{1,20}$/.test(b.tone || '') ? b.tone : 'info'}` },
          b.text || ''));
        break;
      case 'divider':
        out.push(el('hr', { class: 'rich-hr' }));
        break;
      case 'table': {
        const rows = b.rows || [];
        if (!rows.length) break;
        out.push(el('div', { class: 'rich-table' }, el('table', {},
          el('thead', {}, el('tr', {}, rows[0].map((c) => el('th', {}, c)))),
          el('tbody', {}, rows.slice(1).map((r) => el('tr', {}, r.map((c) => el('td', {}, c))))))));
        break;
      }
      case 'image': {
        if (!/^[0-9a-f]{32}$/.test(b.image || '')) break;
        const width = Number.isInteger(b.width) && b.width >= 10 && b.width <= 100 ? `width:${b.width}%` : null;
        const img = el('img', {
          src: `/api/v1/catalog-products/${encodeURIComponent(itemId)}/content-images/${b.image}`,
          alt: b.text || '', loading: 'lazy', style: width,
        });
        img.addEventListener('error', () => { fig.remove(); });
        const fig = el('figure', { class: `rich-figure${RICH_ALIGNS.includes(b.align) ? ` align-${b.align}` : ''}` },
          img, b.text ? el('figcaption', {}, b.text) : null);
        out.push(fig);
        break;
      }
      case 'page':
      case 'embed':
        out.push(el('section', { class: `rich-${b.kind}` },
          b.title ? el(depth ? 'h6' : 'h5', { class: 'rich-title' }, b.title) : null,
          richBlocks(itemId, b.blocks, depth + 1)));
        break;
      default:
        break;
    }
  }
  return out;
}

// richText is a rich description as plain text, for the clipboard: the server's
// RichText, line for line.
function richText(blocks) {
  const parts = [];
  let n = 0;
  let prev = '';
  for (const b of blocks || []) {
    let text = '';
    if (b.kind === 'bullet') text = `- ${b.text || ''}`;
    else if (b.kind === 'ordered') { n = prev === 'ordered' ? n + 1 : 1; text = `${n}. ${b.text || ''}`; }
    else if (b.kind === 'table') text = (b.rows || []).map((r) => r.join(' | ')).join('\n');
    else if (b.kind === 'page' || b.kind === 'embed') text = `${b.title || ''}\n\n${richText(b.blocks)}`.trim();
    else if (b.kind !== 'divider') text = b.text || '';
    const listed = b.kind === 'bullet' || b.kind === 'ordered';
    if (text) {
      if (parts.length && listed && (prev === 'bullet' || prev === 'ordered')) parts[parts.length - 1] += `\n${text}`;
      else parts.push(text);
    }
    prev = b.kind;
  }
  return parts.join('\n\n');
}

// descriptionView is what a product says about itself: its rich description where
// the release carries one, its plain description otherwise, and nothing at all
// where it has neither — or, given a fallback, that sentence.
//
// The plain description is Markdown, rendered by the console's one closed renderer
// (markdown.js, ADR-0250). Product managers wrote headings, lists and emphasis into
// it, and the shop printed the hashes and asterisks. The renderer escapes every
// character of the source before it parses and builds every tag itself, with an
// allowlist for link targets, so its output is the one string this page assigns as
// markup: what a product manager writes still cannot become script in a customer's
// browser. A soft line break stays a line break, so a description written as plain
// text before reads as it did.
function descriptionView(item, fallback) {
  const rich = richOf(item);
  if (rich) return el('div', { class: 'product-description rich' }, richBlocks(item.id, rich));
  const text = descriptionOf(item);
  if (text) {
    const box = el('div', { class: 'product-description md' });
    box.innerHTML = renderMarkdown(text);
    return box;
  }
  return fallback ? el('p', { class: 'muted' }, fallback) : null;
}

// descriptionText is descriptionView as text, for the clipboard. A plain
// description goes as its Markdown source: the markers are how a list or a
// heading survives being pasted into a mail, where the flattened prose of
// markdownToPlain would lose them.
function descriptionText(item) {
  const rich = richOf(item);
  return rich ? richText(rich) : descriptionOf(item);
}

// The typeface stacks the server ships, mirrored here because the page paints
// with them. The server refuses a name that is not one of these, so the two
// cannot drift into a catalogue naming a face the page has no stack for.
const TYPEFACES = {
  system: 'system-ui, -apple-system, "Segoe UI", Roboto, sans-serif',
  humanist: '"Segoe UI", Candara, Optima, "Trebuchet MS", sans-serif',
  serif: 'Georgia, Cambria, "Times New Roman", serif',
  mono: 'ui-monospace, "SF Mono", "Cascadia Mono", Menlo, monospace',
};

// applyTheme paints the catalogue's brand, deriving every shade from the one
// colour that is stored.
//
// The derivation lives in theme.js and is reused rather than repeated: eleven
// copies of it is eleven places for one to be wrong, and the one that matters is
// --accent-ink, which decides whether a button's label is readable on whatever
// colour somebody picked (ADR-0263).
//
// The sign-in screen keeps the operator's brand, because a catalogue is resolved
// from who you are and nobody is signed in yet. So a first-time visitor sees the
// operator's face until their catalogue answers; a returning one is painted from
// the cache before the first frame, which is what the cache is for.
function applyTheme(catalog) {
  const theme = (catalog && catalog.theme) || {};
  const root = document.documentElement;

  // applyAccent with nothing clears the overrides, which falls back to the
  // instance brand this page already declared — the right answer for a catalogue
  // that has no face of its own.
  applyAccent(theme.accent || '');
  if (theme.typeface && TYPEFACES[theme.typeface]) {
    root.style.setProperty('--font-sans', TYPEFACES[theme.typeface]);
  }
  try {
    // Remember which catalogue this was painted for. Without the id the cache
    // would repaint a returning visitor in somebody else's brand after their
    // assignment changed — worse than the flash it exists to prevent.
    localStorage.setItem('portal.theme', JSON.stringify({
      id: catalog && catalog.id, accent: theme.accent, typeface: theme.typeface,
    }));
  } catch { /* private window */ }
}

// paintFromCache runs before anything is fetched, so a returning visitor sees
// their own brand from the first frame. The server always wins: applyTheme
// overwrites this once the catalogue answers, and an unreachable server leaves
// the cached paint intact — the discipline ADR-0113 established.
function paintFromCache() {
  try {
    const cached = JSON.parse(localStorage.getItem('portal.theme') || 'null');
    if (cached) applyTheme({ id: cached.id, theme: cached });
  } catch { /* nothing cached, or no storage */ }
}

const state = {
  // The tile layout (ADR-0525): the catalogue whose row is open
  // in full, and the product whose page is open. Empty is the start page.
  tileSection: '',
  productPage: '',
  // tasks are the open tasks of the orders on this page (ADR-0416); taskOpen is
  // the one whose form is open, and taskError what answering it last said.
  tasks: [],
  tasksTruncated: false,
  // loaded says the first load has finished. Until it has, nothing on the page is
  // known — not the catalogue, not what this person holds — and a screen that drew
  // its "none" there would say "no catalogue is assigned to you" for the seconds the
  // server takes to answer.
  loaded: false,
  taskOpen: '',
  taskError: '',
  catalog: null,
  // every catalogue this person reaches, highest rank first, and which release each
  // product in the merged release came from (ADR-0522)
  catalogs: [],
  releaseOf: {},
  release: null,
  orders: [],
  // held is what the inventory says this person already has, as itemId -> since.
  // It is read from the inventory and not derived from the orders on this page:
  // the order that granted a right is deleted by retention long before the right
  // ends, and a catalogue that marked from orders would stop marking on the
  // ninetieth day (ADR-0312).
  held: new Map(),
  heldCount: new Map(),
  heldEntry: new Map(),
  // principals is the directory as it was read, and directory is the same thing as
  // principalId -> name.
  //
  // An order names people by id and by nothing else, because a name copied into a
  // record outlives the reason for holding it (ADR-0314).
  // The same decision leaves the other half to the screen: a name is resolved when
  // the screen is rendered. This is that resolution, read once per load rather
  // than per row — and read once for both readers of it, the column and the
  // recipient picker, which were otherwise two calls for one list.
  principals: [],
  directory: new Map(),
  chosen: new Set(),
  busy: false,
  error: '',
  // lineActions is what each held position offers this person (ADR-0429), as
  // "orderId|lineKey" -> the actions the server answered, each with whether the
  // position takes it now. acting is the action whose form is open, actingCommand
  // the command id that form sends — one per opening, so a double click is one
  // request to the process — and actionSent the last action asked, shown under its
  // position.
  lineActions: new Map(),
  // actionsAsked is which positions' actions this load has asked for already.
  actionsAsked: new Set(),
  acting: '',
  actingCommand: '',
  actionSent: null,

  // --- Who is reading, and whether anybody is ---------------------------------

  // me is the answer to GET /api/v1/auth/me, read once per load and consumed by
  // everything on the page that depends on it. One read rather than two: the gate
  // below and loadWhoIAm asked the same question, and two answers to it can
  // disagree.
  me: null,
  // needSignIn is the case this page had no answer for: enforcement is on and
  // nobody is signed in, so every route here answers 401. It is set only by a
  // refusal — an unreadable answer leaves it false, because not knowing who
  // somebody is is not the same as knowing they are nobody.
  needSignIn: false,
  // providers is whatever the server federates its login to, empty where it
  // federates nothing. Read before the form is drawn, because on an installation
  // that has one there may be no password to type at all.
  providers: [],
  // registerURL is where somebody with no account starts, empty where the
  // instance does not offer that (ADR-0126).
  registerURL: '',
  // recovery is whether the instance mails a link to set a new password
  // (ADR-0526); the sign-in offers "forgot password" only
  // where it does.
  recovery: false,
  // signinError is what the last attempt is waiting to say, as a catalogue key.
  // A key and not a sentence: the page is redrawn on every keystroke of state and
  // a sentence captured in one locale would survive the language switch.
  signinError: '',
  // signinBusy is an attempt in flight — one at a time, or an impatient second
  // press spends one of the five tries the throttle counts.
  signinBusy: false,
  // signinUser is what was typed into the username field, kept because an attempt
  // redraws the page twice — once to say it is busy, once to say what happened —
  // and a field rebuilt from nothing comes back empty. Somebody who mistyped their
  // password would have to retype their name as well, which is the small cruelty
  // that turns a second attempt into a telephone call. The password is deliberately
  // not kept: clearing it is what every login does, and it is what somebody
  // retyping expects to find.
  signinUser: '',

  // --- What the mockups add: a shell with three destinations, a cascade that
  // remembers where it is, and a basket that survives moving between products.

  // view is which of the three the nav is on.
  view: 'catalog',
  // reports says which of the two reports that name people this reader may open
  // (ADR-0515): team, how many people name
  // them as line manager, and organisations, the catalogues they are a customer
  // responsible of. report is the one on screen: its period, its catalogue, what
  // it answered and whether it is being read.
  reports: { team: 0, organisations: [] },
  report: { scope: '', catalog: '', from: '', to: '', data: null, loading: false, failed: false },
  // group and offering are where the cascade stands. A column shows nothing until
  // the one to its left is chosen, which is what makes it a cascade rather than
  // four lists — and it is *selection* rather than filtering, because a
  // decomposition is read one branch at a time.
  //
  // group is null for "every group", the way category is, because it is an
  // attribute and every heading is a legitimate answer. offering is the empty
  // string because it names a product, and "no product chosen" is not one.
  group: null,
  offering: '',
  // step is which of the cascade's four columns a narrow screen shows (ADR-0417).
  // A wide one shows all four and never reads it: the columns side by side are the
  // point of the screen there. A phone cannot hold four columns, so it shows one
  // and moves right as somebody chooses — which is the order a cascade is read in
  // anyway. Choosing in a column advances it; the stepper's back button retreats.
  step: 0,
  // basket is every item id chosen so far, across products. It is the whole
  // reason this is a two-step order now: the previous page ordered the moment a
  // card's button was pressed, so two bundles were two orders, two approvals and
  // two provisioning runs for one decision somebody made once.
  basket: new Set(),
  // variants is which shapes of each product were chosen, as itemId -> [variantId].
  //
  // Kept beside the basket rather than on the basket entry, because the product
  // that carries variants is usually not the one that was clicked: somebody orders
  // a bundle and the colour belongs to the phone inside it. Nothing is answered in
  // advance — variants are unordered on purpose, so there is no first one to fall
  // back on, and a pre-selected colour would be shipped to everybody who did not
  // look. A list rather than a single answer, because the catalogue's own rule is
  // that the same product in two shapes is something the orderer may keep both of,
  // where the product says it may be held more than once.
  variants: {},
  // inBasket is whether the basket screen is showing instead of the cascade. Not
  // a fourth nav entry: the mockups make it the next step of the same screen,
  // reached and left by the action row.
  inBasket: false,
  // forWhom is the recipient an order is placed for, empty for oneself. What is
  // sent: a principal id picked from the directory, or whatever was typed — the
  // server resolves a principal id, a username, a directory id or a mail address
  // (ADR-0356).
  forWhom: '',
  // svc is "my services" narrowed: whose (mine, other people's, or both), a word
  // typed into its search, and a phase (ready, being set up, waiting on a task,
  // ended). svcOpen is the entry whose positions, tasks and actions are open.
  svc: { who: 'me', q: '', phase: '' },
  svcOpen: '',
  // svcHistory is the entry whose older, settled orders are shown too.
  svcHistory: '',
  // info is the service whose details are open, empty for none.
  info: '',
  // favourites is what this person marked, as ids — a bookmark and never an
  // entitlement (ADR-0348). Held as a Set because every row asks
  // "is this one of mine" while the cascade renders.
  favourites: new Set(),
  // favouritesOnly narrows the cascade to marked products, which is what a
  // shortcut list is for. It is a filter over the columns rather than a fourth
  // destination in the nav: a favourite is still a product in the catalogue, and
  // pulling it onto its own screen would hide what it is part of.
  favouritesOnly: false,
  // query is what somebody is looking for. A search is not a fifth column: while
  // it is set the cascade is replaced by a flat list of matches, each showing the
  // path it sits on (ADR-0355).
  query: '',
  // forWhomLabel is what the field shows while forWhom holds what is sent. The
  // two differ after somebody picks from the directory: the field reads "Ada
  // Lovelace" and the order carries the principal id, because a display name is
  // not something the server can resolve and an id is not something a person can
  // read (ADR-0356).
  // category narrows the cascade to one heading
  // (ADR-0360). Three values, because
  // there are three questions: null is every heading, '' is the bucket for
  // products that carry none, and anything else is that heading.
  category: null,
  forWhomLabel: '',
  // people is the principals directory, users only, loaded once and only for a
  // caller who may order in somebody else's name. It is the list every member and
  // assignee picker in Atlas already reads (ADR-0073).
  people: [],
  // canOrder is whether an order can be placed at all, which is not a permission
  // but an identity: the server refuses an order with no orderer, because one has
  // nobody to notify and nobody to hold responsible. With enforcement off there is
  // nobody to be, so the catalogue is readable and an order is not — and the page
  // says so rather than offering a button that fails at the end
  // (ADR-0377).
  canOrder: false,
  // meID is the account reading, which is what addresses its picture. Separate
  // from meName because a name is for a person to read and an id is for a URL.
  meID: '',
  // meName is whoever is reading, as a name rather than an id: the display name
  // the account carries, its username where it has none, and empty where there is
  // nobody to be. It is what the corner says when no recipient has been chosen —
  // see renderNav.
  meName: '',
  // mayOrderForOthers mirrors the gate the server enforces
  // (ADR-0349). The page asks so it can leave the field
  // out, rather than offering something that answers 403 — a field somebody may
  // not use is worse than no field, because it looks like a permission that
  // failed rather than one they never had.
  mayOrderForOthers: false,
  // mayFollowProcess is whether this reader may open the instance fulfilling an
  // order. It is an operations surface — every route that finds or opens an
  // instance is operator-only — so the link is offered to whoever may follow it
  // and to nobody else.
  mayFollowProcess: false,
  // config holds what somebody filled in per product, keyed by item id and then by
  // the form's own field key (ADR-0358).
  //
  // Kept in state rather than read off the page at the last moment, because the
  // basket is redrawn whenever anything on it changes and a rendered form does not
  // survive its container being replaced. What was typed is captured back into here
  // before each redraw and handed to the form again as its prefill.
  config: {},
  // configError names the product whose form is not valid yet, empty for none;
  // configTaken says the reason is a name already taken (ADR-0519).
  configError: '',
  configTaken: false,
  // editing names the position whose details are open for correction, as
  // "<orderId>|<itemId>", empty for none (ADR-0359).
  editing: '',
  // following is what the process link last found, by order id. Kept per row
  // because the question was asked from a row: an answer at the top of the page is
  // off-screen for whoever pressed a button further down, and a button whose
  // answer nobody sees is a button that did nothing.
  following: new Map(),
};

// --- The four levels the mockups draw ---------------------------------------
//
// Atlas has no "Kategorie / Bundle / Marktleistung / Service" typing: an item is
// an item, and the hierarchy is the containment graph, of any depth. So the
// columns are derived from *position in that graph* rather than read from a
// field that does not exist:
//
//   Bundle        — an item nothing else contains
//   Marktleistung — what a bundle directly contains
//   Service       — what a Marktleistung directly contains
//
// Kategorie has no source at all. It is rendered as the catalogue itself and
// says so, rather than inventing a grouping: a column filled with a guess is
// worse than one that explains what it is waiting for.

// parentIn names the item that directly contains this one, or "" for a root.
//
// Both kinds of containment count. Whether something can be taken out of the whole
// is a different question from whether it sits inside it, and this one is about
// where it sits.
function parentIn(rel, child) {
  return parentMap(rel || {}).get(child) || '';
}

// levelOf says what one position is called, and it is the only thing that does
// (ADR-0383).
//
// Atlas has no Bundle/Marktleistung/Service typing: an item is an item, and the
// hierarchy is the containment graph. So the level is read off position in that
// graph — once, here, rather than once per view. The cascade used depth and the
// basket used *kind*, so the direct part of a bundle was a Marktleistung in one
// column and a Service in the other: one position, two names, on one screen.
//
// A root that contains nothing is not a bundle. A bundle is a thing made of other
// things, and announcing a single product as one says something untrue about it
// in the one word the column has. It is an offering — what the catalogue's own
// vocabulary calls a thing that is offered on its own.
//
// Depth beyond the third level keeps the third name. The screen has three columns
// and a deeper graph has to land somewhere; calling it a service is true of it,
// and inventing a fourth word for a shape nobody has drawn would not be.
function levelOf(rel, id) {
  // Depth from the one walk that already knows how to do it, cycles and all. A
  // second traversal written here would be a second place for "how deep is this"
  // to be answered, which is the shape of the defect this rule exists to remove.
  //
  // Two levels, not three. A bundle is offered as a Marktleistung — it holds the
  // orchestration, and the services behind it hold their own provisioning — so a
  // root is a Marktleistung whether or not it carries parts, and everything behind
  // one is a service however deep it sits. The Bundle level is not answered
  // differently, it is gone: asking whether something is a bundle or an offering
  // was the question that announced a single product as something made of other
  // things, and there is no third word for a service two edges down that would be
  // truer than "service".
  return depthOf(rel || {}, id) === 0 ? 'offering' : 'service';
}

// levelName is that answer in the reader's language, and the same word the column
// heads carry — which is the whole point of there being one rule.
function levelName(rel, id) {
  return t(`col.${levelOf(rel, id)}`);
}

// partsOf returns what an item directly carries, integral parts first.
//
// The two kinds stay apart, because they mean opposite things to a basket: an
// inclusion is a consequence of ordering the whole and never deselectable, an
// option is an offer.
function partsOf(release, id) {
  const inc = ((release.includes || {})[id] || []).map((x) => ({ id: x, integral: true }));
  const opt = ((release.options || {})[id] || []).map((x) => ({ id: x, integral: false }));
  return [...inc, ...opt];
}

// levelsOf returns the four columns for where the cascade currently stands.
// categoriesOf is every heading this release's top-level products carry, plus the
// bucket for the ones that carry none (ADR-0360).
//
// Sorted alphabetically, because a heading is a string and there is nothing on it
// to sort by. An ordering of its own would be the entity the decision refused,
// arriving through the back door. The bucket is always last and only appears when
// something is in it: a heading for nothing is a heading nobody can use, and
// hiding uncategorised products entirely would lose them.
//
// Both of those live in headingsOf below, with the reading of the heading itself,
// because the services view draws the same two columns off a different set of
// products — and a second implementation of this is how the two screens came to
// disagree about a heading once already.
function categoriesOf(release) {
  return headingsOf(products(release), 'category');
}

// headingOf is one product's heading, in the language this page is being read in.
//
// Two fields and not one: the string on the product is the KEY — what everything
// groups by, what a search hit sets to open the cascade at the right column, what
// an already published release holds — and the map beside it is how that key is
// written for a reader (ADR-0412). Where the
// catalogue has no translation the key renders, which is every product written
// before the field existed and every catalogue declaring one language.
//
// It reads through textOf, so a heading reaches a reader by exactly the rule every
// other text on this page does: the page's own locale first, then whatever the
// catalogue does have. The two language lists are not the same list, and a heading
// stored in German and French with nothing shown to an English reader is the gap
// the description already learned about.
function headingOf(item, field) {
  const key = ((item || {})[field] || '').trim();
  if (!key) return '';
  return textOf((item || {})[`${field}Texts`], key);
}

// headingsOf collects one of the two heading fields off a set of products: each
// distinct key, and the wording to show it under.
//
// **Sorted by the wording, not by the key.** The wording is what is on the screen,
// and a French reader given a column ordered by German words would be reading an
// order nothing on the page explains. The bucket for products carrying none stays
// last, as before.
//
// Where two products agree on the key and disagree on the wording, the first in
// release order wins — deterministic, because a release is sorted by id. It is not
// a state a published catalogue can be in: publishing refuses the disagreement,
// for the reason it refuses a half-translated heading.
function headingsOf(items, field) {
  const wording = new Map();
  let none = false;
  for (const it of items) {
    const key = (it[field] || '').trim();
    if (!key) { none = true; continue; }
    if (!wording.has(key)) wording.set(key, headingOf(it, field));
  }
  const out = [...wording].map(([key, text]) => ({ key, text }))
    .sort((a, b) => a.text.localeCompare(b.text, locale));
  if (none) out.push({ key: '', text: '' });
  return out;
}

// inCategory reports whether a top-level product belongs under the heading now
// selected. null is every heading, which is what the shop opens on.
// groupsOf is every product group named by the products under the heading now
// open, and the bucket for the ones that name none.
//
// Narrowed by the category on purpose. A group has no record and therefore no
// category of its own — the product carries both strings and the chain is
// assembled per product. Built from every product in the catalogue instead, the
// column would offer groups under a heading that holds none of their products.
//
// The consequence, which is a property and not a fault: a group whose products sit
// in two categories appears under both. Nothing is contradicted, because nothing
// anywhere claims a group belongs to one.
//
// Sorted and bucketed like the categories above, through the same function and
// for the reasons given there.
function groupsOf(release) {
  return headingsOf(products(release).filter(inCategory), 'productGroup');
}

// inGroup reports whether a product belongs under the group now selected. null is
// every group, which is what the shop opens on.
function inGroup(item) {
  if (state.group === null) return true;
  return (item.productGroup || '').trim() === state.group;
}

function inCategory(item) {
  if (state.category === null) return true;
  return (item.category || '').trim() === state.category;
}

function levelsOf(release) {
  const offerings = products(release).filter(inCategory).filter(inGroup)
    .map((i) => ({ id: i.id, integral: false }));
  // Everything behind the chosen product, however deep, rather than one level of
  // it. A Marktleistung holds the orchestration and the services behind it hold
  // their own provisioning, so a service two edges down is a service like any
  // other — and the level that used to sit between them is what made one position
  // carry two names.
  const services = state.offering ? descendantsOf(release, state.offering) : [];
  return { offerings, services };
}

// descendantsOf is everything one product carries, at any depth, integral parts
// first and each kept apart by how it arrived.
//
// Depth-first and cycle-safe. A part reached twice — included by the whole and
// offered beside it, or shared by two branches — is listed once, as it was first
// reached: an entry that appeared twice would be two rows for one service, and
// ticking either would be the same position.
function descendantsOf(release, id) {
  const out = [];
  const seen = new Set([id]);
  const walk = (at, integral) => {
    for (const part of partsOf(release, at)) {
      if (seen.has(part.id)) continue;
      seen.add(part.id);
      // Integral only all the way down: a service included by something that was
      // itself an offer is only in the order if that offer was taken.
      out.push({ id: part.id, integral: integral && part.integral });
      walk(part.id, integral && part.integral);
    }
  };
  walk(id, true);
  return out;
}

// carriedBy reports whether choosing this whole already brings the part, at any
// depth. An integral part is not a separate choice, and offering to add one that
// is already coming would put the same thing in a basket twice.
function carriedBy(release, whole, part) {
  const seen = new Set();
  const walk = (id) => {
    if (seen.has(id)) return false;
    seen.add(id);
    for (const p of (release.includes || {})[id] || []) {
      if (p === part || walk(p)) return true;
    }
    return false;
  };
  return walk(whole);
}

// missingPart reports whether an always-included part is missing from a bundle this
// person holds: the bundle is held, the part is not — it was given back on its own,
// or its position was withdrawn before it was provisioned. Such a part is ordered
// again by itself, which is what "always included" cannot mean for somebody who
// already has the rest (ADR-0312, amended 2026-10-28). Only the direct whole
// counts: a part of a part that is itself missing comes back with that part.
function missingPart(release, id) {
  if (state.held.has(id) || orderedAlready(id)) return false;
  return Object.entries(release.includes || {})
    .some(([whole, parts]) => parts.includes(id) && state.held.has(whole));
}

// orderedAlready reports whether one of this person's orders still has a position
// for the item on its way — placed, waiting or being provisioned. It is not held
// yet, and offering it again would place a second order for something already
// coming: the server does not compare orders with each other.
function orderedAlready(id) {
  for (const o of state.orders || []) {
    if (state.meID && o.recipient && o.recipient !== state.meID) continue;
    for (const l of o.lines || []) {
      if (l.itemId === id && ['pending', 'running', 'blocked'].includes(l.status)) return true;
    }
  }
  return false;
}

// carriedByChoice reports whether something else in the basket always brings this
// item, so that choosing it as well would be the same position twice.
function carriedByChoice(release, id) {
  for (const chosen of state.basket) {
    if (chosen !== id && carriedBy(release, chosen, id)) return true;
  }
  return false;
}

// inBasketNow reports whether an item is chosen, directly or because something
// chosen always carries it.
function inBasketNow(release, id) {
  if (state.basket.has(id)) return true;
  for (const chosen of state.basket) {
    if (carriedBy(release, chosen, id)) return true;
  }
  return false;
}

// api reads one route, and its failures carry their status.
//
// The status used to live only inside the message string, which made "was this
// refused or did it break" a question about parsing text. It is the difference
// between showing somebody a sign-in and showing them an error, so it travels as
// a field.
async function api(path, options) {
  const res = await fetch(path, { credentials: 'same-origin', ...options });
  if (!res.ok) {
    const err = new Error(`${res.status} ${await res.text()}`);
    err.status = res.status;
    throw err;
  }
  return res.status === 204 ? null : res.json();
}

// readMe asks who is reading, and is the gate everything else on this page stands
// behind.
//
// A 401 here is the defect this answers. With enforcement on and no session every
// route the shop reads is refused: the catalogue read was swallowed and drawn as
// "no catalogue is assigned to you", which is a statement about entitlement and
// not about authentication, and the orders read was not swallowed at all — so what
// a visitor got was an error line with an HTTP status in it, no catalogue, and
// nothing anywhere offering the sign-in that would have fixed it.
//
// Anything else is not a refusal. Unreadable is not forbidden, and the honest
// response to not knowing is to carry on and offer less: the page loads as it
// always did, and the controls that need an identity are simply not drawn.
async function readMe() {
  state.me = null;
  state.needSignIn = false;
  try {
    state.me = await api('/api/v1/auth/me');
  } catch (e) {
    state.needSignIn = e.status === 401;
  }
  if (state.needSignIn) forgetTheReader();
}

// forgetTheReader drops what was resolved for whoever was here, because nobody is
// now. It matters on the second way in: a session that ran out leaves a catalogue,
// a release and a basket behind, and a sign-in screen drawn over them names
// somebody else's catalogue in its heading and marks it with their brand while
// asking who you are. Nothing is disclosed — it was this browser's own tab — but a
// page that keeps presenting a catalogue as yours after establishing that you are
// nobody is a page saying two things at once.
function forgetTheReader() {
  state.loaded = false;
  state.catalog = null;
  state.catalogs = [];
  state.release = null;
  state.releaseOf = {};
  state.orders = [];
  state.held = new Map();
  state.heldCount = new Map();
  state.heldEntry = new Map();
  state.favourites = new Set();
  state.principals = [];
  state.directory = new Map();
  state.basket = new Set();
  state.me = null;
  loadWhoIAm();
}

// loadSignInOptions reads what the sign-in screen may offer before anybody has a
// session. Both routes are public for exactly this reason, both answer "nothing
// configured" as an ordinary answer, and neither failing may cost the password
// form — which is the one control that works everywhere.
async function loadSignInOptions() {
  state.providers = [];
  state.registerURL = '';
  state.recovery = false;
  try {
    const list = await api('/api/v1/auth/providers');
    state.providers = Array.isArray(list) ? list : [];
  } catch { /* no provider, or the server could not say — the password form stands */ }
  try {
    const cfg = await api('/api/v1/settings/registration');
    if (cfg && cfg.enabled && cfg.url) state.registerURL = cfg.url;
  } catch { /* registration off or unreachable — the line stays hidden */ }
  try {
    const rec = await api('/api/v1/auth/password-recovery');
    state.recovery = !!(rec && rec.enabled);
  } catch { /* recovery off or unreachable — the line stays hidden */ }
}

// loadCatalogue reads every catalogue this person is the audience for and their
// newest releases, and lays the releases over one another
// (ADR-0522): the shop offers what all of them offer.
// The highest-ranked catalogue is the one whose name, theme and languages the page
// wears.
async function loadCatalogue() {
  let catalogs = [];
  try {
    catalogs = await api('/api/v1/shop/catalogs');
  } catch (e) {
    // A server without the route answers 404: it still knows one catalogue per
    // person, and that one is asked for as before.
    if (!e || e.status !== 404) throw e;
    try {
      const one = await api('/api/v1/shop/catalog');
      catalogs = one ? [one] : [];
    } catch (e2) {
      // 404 here is the ordinary "you are the audience for nothing" answer, not a
      // failure: the page says so rather than showing an error. Anything else is a
      // failure, and is said as one — read as "none assigned", a server that could
      // not answer told people they had no catalogue.
      if (!e2 || e2.status !== 404) throw e2;
    }
  }
  state.catalogs = Array.isArray(catalogs) ? catalogs : [];
  const catalog = state.catalogs[0] || null;
  state.catalog = catalog;
  applyTheme(state.catalog);
  // The catalogue decides which languages there are to choose between, so the
  // choice is settled onto one of them the moment it is known — before anything
  // is drawn, or the first paint would be in a language the switch cannot show as
  // chosen.
  settleLocale();
  // The newest release of each catalogue, and only that: a catalogue that is
  // worked on has hundreds, and the list route sent all of them (?limit=1,
  // releaseindex.go). Asked for all catalogues at once rather than one after
  // another, so the answers' times do not add up.
  const answers = await Promise.all(state.catalogs.map((c) =>
    api(`/api/v1/catalogs/${encodeURIComponent(c.id)}/releases?limit=1`)));
  const newest = answers.filter((r) => r && r.length).map((r) => r[0]);
  // Unchanged releases are kept as they are: a refresh that found nothing new
  // must not throw away what the page worked out from them (memo below).
  const same = (state.newest || []).length === newest.length
    && newest.every((r, i) => state.newest[i].id === r.id);
  if (same && state.release) return;
  state.releaseOf = {};
  state.release = newest.length ? mergeReleases(newest) : null;
  // Kept apart as well: the tile layout draws one row per catalogue, and a merged
  // release no longer says which catalogue offered what.
  state.newest = newest;
}

// mergeReleases lays releases over one another, highest-ranked first, into the one
// release the rest of the page reads. A product several of them carry is taken from
// the first; what makes it up (includes, options and every other map keyed by product)
// comes with it from that same release. Categories are headings over this list, so two
// catalogues' "Mail" become one heading. state.releaseOf remembers which release each
// product came from: an order names one release, so a basket is placed per release.
function mergeReleases(releases) {
  const owner = {};
  for (const r of releases) {
    for (const it of r.items || []) {
      if (!(it.id in owner)) owner[it.id] = r.id;
    }
  }
  state.releaseOf = owner;
  if (releases.length === 1) return releases[0];
  const isMap = (v) => v && typeof v === 'object' && !Array.isArray(v);
  const out = { ...releases[0], items: [], withoutApproval: [] };
  const mapKeys = new Set();
  for (const r of releases) {
    for (const [key, value] of Object.entries(r)) if (isMap(value)) mapKeys.add(key);
  }
  for (const key of mapKeys) out[key] = {};
  for (const r of releases) {
    for (const it of r.items || []) {
      if (owner[it.id] === r.id && !out.items.some((x) => x.id === it.id)) out.items.push(it);
    }
    for (const id of r.withoutApproval || []) {
      if (owner[id] === r.id && !out.withoutApproval.includes(id)) out.withoutApproval.push(id);
    }
    for (const key of mapKeys) {
      for (const [id, v] of Object.entries(r[key] || {})) {
        if (owner[id] === r.id && !(id in out[key])) out[key][id] = v;
      }
    }
  }
  return out;
}

// loadOrdersAndTasks reads this person's orders and the open tasks on orders at once,
// then merges the tasks' orders into the list.
async function loadOrdersAndTasks() {
  const [orders, tasks] = await Promise.all([api('/api/v1/orders'), fetchTasks()]);
  state.orders = orders;
  mergeTasks(tasks);
}

// loadHeld reads what this person holds, and loadFavourites what they have marked.
// Both are facts about an account, and with enforcement off there is no account —
// the server says so rather than inventing an empty answer, which is right of the
// server and must not take the page down with it. An unreadable per-person list is
// a list missing, not a catalogue missing (ADR-0377).
async function loadHeld() {
  let held = new Map();
  const count = new Map();
  const first = new Map();
  try {
    const inv = await api('/api/v1/inventory');
    held = new Map(((inv && inv.items) || []).map((i) => [i.itemId, i.since]));
    // How many of each: a product that may be held more than once (two licences,
    // two monitors) is one entry per right, and "my services" says how many.
    for (const i of (inv && inv.items) || []) {
      count.set(i.itemId, (count.get(i.itemId) || 0) + 1);
      if (!first.has(i.itemId)) first.set(i.itemId, i);
    }
  } catch { /* nobody holds anything when there is nobody */ }
  state.held = held;
  state.heldCount = count;
  state.heldEntry = first;
}

// loadReports asks which reports with names this reader may open. A failure offers
// none: the tabs are an addition, and a shop that cannot say draws the three it
// always had.
async function loadReports() {
  try {
    const got = await api('/api/v1/shop/reports');
    state.reports = { team: (got && got.team) || 0, organisations: (got && got.organisations) || [] };
  } catch {
    state.reports = { team: 0, organisations: [] };
  }
}

async function loadFavourites() {
  let favourites = new Set();
  try {
    const favs = await api('/api/v1/shop/favourites');
    favourites = new Set((favs && favs.itemIds) || []);
  } catch { /* and nobody has marked anything */ }
  state.favourites = favourites;
}

// loadDirectory reads the directory, for the columns that show who an order is for.
// Any authenticated caller may read it (ADR-0073), and a reader who is nobody cannot
// — so a failure leaves the map empty and every row falls back to the id, which is
// what those rows showed before.
async function loadDirectory() {
  try {
    state.principals = (await api('/api/v1/principals')) || [];
    state.directory = new Map(state.principals.map((p) => [p.id, p.name]));
  } catch {
    // No directory, no names — the ids still say who.
    state.principals = [];
    state.directory = new Map();
  }
}

async function load() {
  state.error = '';
  state.actionsAsked = new Set();
  // First, because everything below needs a session: a load that read the
  // catalogue first would spend a refusal before establishing there is nobody to
  // refuse, and would then have to unpick which of the two answers it was.
  await readMe();
  if (state.needSignIn) {
    await loadSignInOptions();
    render();
    return;
  }
  // Every read at once. Only the catalogue is a chain inside (its releases are
  // read under its id); a position's actions are asked when its entry is opened
  // (askLineActions). Read one after another the answers' times added up to the
  // seconds the shop said it was loading. A failure still fails the load, as it
  // did when the reads were in turn.
  await Promise.all([
    loadCatalogue(),
    loadOrdersAndTasks(),
    loadHeld(),
    loadFavourites(),
    loadDirectory(),
    loadReports(),
  ]);
  loadWhoIAm();
  // A link the page was opened with is applied once there is a catalogue to apply
  // it to; later loads leave the reader where they are.
  if (!state.loaded && location.hash) {
    applyRoute(location.hash);
    routeStep = `${state.view}|${state.productPage}|${state.svcOpen}`;
  }
  state.loaded = true;
  render();
  startRefresh();
}

// loadWhoIAm asks what this account may do, and nothing else.
//
// The page had no idea who was reading it. That was fine while every screen was
// the same for everybody, and stopped being fine the moment ordering in somebody
// else's name became a role: the field was drawn for every visitor and answered
// 403 for almost all of them. Roles come from the same record the session
// snapshots them from, so what the page hides and what the server refuses cannot
// drift apart.
//
// It reads the answer readMe already has rather than asking again. Two reads of
// one question is one round trip too many and, worse, two answers that can
// disagree: a session that expires between them would leave the page holding a
// catalogue for somebody it has just decided is nobody.
function loadWhoIAm() {
  state.mayOrderForOthers = false;
  state.canOrder = false;
  state.meName = '';
  state.meID = '';
  state.people = [];
  const me = state.me;
  // Nothing was readable. Offer less rather than guess more: the ordinary shop
  // still works, ordering for somebody else simply is not offered.
  if (!me) return;
  const user = (me && me.user) || {};
  const roles = user.roles || [];
  // The name, not the id. An id in the corner is the account's identifier and not
  // an answer to "who am I signed in as" — and the same corner shows a recipient's
  // display name when one is chosen, so the two halves of one label would
  // otherwise be two different kinds of thing.
  state.meName = String(user.displayName || user.username || '').trim();
  state.meID = String(user.id || '').trim();
  // The server's own rule, mirrored rather than guessed: an order needs an
  // identity, and what makes one is a principal carrying a user id.
  state.canOrder = state.meID !== '';
  // With enforcement off there is nobody to be, exactly as the server has it.
  // Ordering in somebody else's name is a question about authority, and it only
  // arises where an order can be placed at all. Offered without an identity it
  // would be a field whose every use ends in a refusal.
  state.mayOrderForOthers = state.canOrder &&
    (!me.authEnabled || roles.some((r) => r === 'operator' || r === 'admin'));
  // Whether the instance view is reachable at all. Not tied to canOrder: somebody
  // may follow an order they did not place, and a reader with no identity in an
  // unenforced deployment may follow anything the server will answer.
  state.mayFollowProcess = !me.authEnabled ||
    roles.some((r) => r === 'operator' || r === 'admin');
  if (!state.mayOrderForOthers) return;
  // From the directory the load already read, rather than a second call for the
  // same list. Users only: a group cannot receive an order, because an entitlement
  // is held by a person, and offering a team would produce a recipient the server
  // refuses.
  //
  // An empty directory leaves the field taking a typed id. A picker that could not
  // load is a convenience missing, not a screen broken.
  state.people = state.principals.filter((e) => e.type === 'user');
}

// signIn posts the password form and, on success, loads the shop the visitor
// asked for.
//
// It stays here. The Console's sign-in lands on the Console, which is the wrong
// product for somebody who followed a link from a mail to order a laptop and
// holds no Console role — they would land in a shell whose every entry is missing
// and have to find their own way back. The endpoints are the same; only where it
// returns to differs, and that is the whole reason this screen exists rather than
// a redirect.
async function signIn(username, password) {
  if (state.signinBusy) return;
  state.signinBusy = true;
  state.signinError = '';
  render();
  try {
    await api('/api/v1/auth/login', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ username, password }),
    });
  } catch (e) {
    state.signinBusy = false;
    state.signinError = signInFailureText(e);
    render();
    return;
  }
  state.signinBusy = false;
  await load();
}

// signInFailureText names what refused the attempt, as a catalogue key.
//
// A 401 is the only answer that is about the credentials, and it stays vague: the
// server refuses an unknown account and a wrong password identically so a login
// cannot be read as a directory, and this screen must not undo that.
//
// A 429 is the throttle (ADR-0197), and it is a different
// failure entirely — it refuses the *attempt*, before the password is looked at,
// once five have been wrong. Reported as a credential failure it is how somebody
// spends a quarter of an hour hunting a password that is already correct. It
// matters more here than on the Console: an operator can read the server log, and
// the person this page is for can only telephone the desk this shop exists to
// save. Saying so leaks nothing, because the throttle counts attempts against
// names that do not exist too.
//
// Anything else is not a credential failure either, and the server's own wording
// does not go onto a pre-auth screen.
function signInFailureText(e) {
  if (e && e.status === 401) return 'signin.wrong';
  if (e && e.status === 429) return 'signin.throttled';
  return 'signin.failed';
}

// renderSignIn is the whole page while nobody is signed in: no nav, no catalogue,
// no basket. Not a banner over the shop — there is no shop to put it over, since
// every route behind this screen answers 401, and a page drawn around empty lists
// would report "you are the audience for nothing" to somebody who is simply not
// signed in yet.
function renderSignIn() {
  const form = el('form', { class: 'card signin' });
  const user = el('input', {
    name: 'username', autocomplete: 'username', required: 'required',
    value: state.signinUser,
    // The field somebody has to fill next: the name on a first visit, the password
    // once the name survived an attempt.
    autofocus: state.signinUser ? null : 'autofocus',
  });
  const pass = el('input', {
    name: 'password', type: 'password', autocomplete: 'current-password', required: 'required',
    autofocus: state.signinUser ? 'autofocus' : null,
  });
  form.addEventListener('submit', (ev) => {
    ev.preventDefault();
    state.signinUser = user.value;
    signIn(user.value, pass.value);
  });
  paint(form,
    el('h2', { class: 'signin-title' }, t('signin.title')),
    el('p', { class: 'muted' }, t('signin.hint')),
    // The callback sends a failed federated attempt back here with ?sso=failed and
    // no reason. The reason is in the server's audit log, where somebody who can
    // act on it will find it, rather than in a URL anybody could send anybody.
    new URLSearchParams(location.search).get('sso') === 'failed'
      ? el('p', { class: 'error' }, t('signin.ssoFailed'))
      : null,
    state.providers.length
      ? el('div', { class: 'providers' },
        // returnTo, because the callback lands wherever the login started and its
        // default is the Console — which is where somebody who followed a link to
        // order a laptop least belongs. The server takes the value from an
        // allowlist of the two pages that can start one of these, so this names a
        // page rather than choosing a destination.
        state.providers.map((p) => el('a', {
          class: 'provider',
          href: `${p.start}${p.start.includes('?') ? '&' : '?'}returnTo=${encodeURIComponent(location.pathname)}`,
        }, `${t('signin.sso')} ${p.name}`)),
        el('p', { class: 'muted or' }, t('signin.or')))
      : null,
    el('label', { class: 'field' }, t('signin.user'), user),
    el('label', { class: 'field' }, t('signin.password'), pass),
    state.signinError
      ? el('p', { class: 'error', role: 'alert' }, t(state.signinError))
      : null,
    el('button', { class: 'primary', type: 'submit', disabled: state.signinBusy },
      state.signinBusy ? t('signin.busy') : t('signin.submit')),
    state.recovery
      ? el('p', { class: 'muted' }, el('a', { href: '/public/password' }, t('signin.forgot')))
      : null,
    state.registerURL
      ? el('p', { class: 'muted' }, `${t('signin.register')} `,
        el('a', { href: state.registerURL }, t('signin.registerLink')))
      : null);
  return form;
}

// products returns what a person picks from: the items nothing else includes.
// A part is shown under the whole it belongs to rather than beside it, or the
// catalogue would read as a list of components.
function products(release) {
  return memo(release, 'products', () => {
    const included = new Set();
    for (const parts of Object.values(release.includes || {})) parts.forEach((p) => included.add(p));
    for (const parts of Object.values(release.options || {})) parts.forEach((p) => included.add(p));
    return (release.items || []).filter((i) => !included.has(i.id));
  });
}

function itemsById(release) {
  return memo(release, 'byId', () => {
    const by = {};
    for (const i of release.items || []) by[i.id] = i;
    return by;
  });
}

// memo remembers what the page works out from a release, per release. A release is
// frozen (ADR-0312) and the page never changes one it has read, so an answer about
// it stays true for as long as the page holds it — and the page asked the same
// questions over and over: every row of "my services" built the whole id map
// again, every level walked every edge again. Keyed by the release object itself,
// so a new release (a refresh that found one) is a new set of answers, and an old
// one is forgotten with it.
const memos = new WeakMap();
function memo(release, key, compute) {
  if (!release || typeof release !== 'object') return compute();
  let m = memos.get(release);
  if (!m) { m = new Map(); memos.set(release, m); }
  if (!m.has(key)) m.set(key, compute());
  return m.get(key);
}

// parentMap is each part's first whole: the includes before the options, in the
// order the release lists them — the same answer parentIn and depthOf each worked
// out by walking every edge, once per question.
function parentMap(release) {
  return memo(release, 'parents', () => {
    const parentOf = new Map();
    for (const [whole, parts] of Object.entries(release.includes || {})) {
      for (const part of parts || []) if (!parentOf.has(part)) parentOf.set(part, whole);
    }
    for (const [whole, parts] of Object.entries(release.options || {})) {
      for (const part of parts || []) if (!parentOf.has(part)) parentOf.set(part, whole);
    }
    return parentOf;
  });
}

// order places one order for everything in the basket.
//
// One order and not one per product, which is the whole reason the basket
// exists: the previous page ordered the moment a card's button was pressed, so
// two bundles were two orders, two approvals and two provisioning runs for one
// decision somebody made once.
//
// recipient travels only when somebody was named. The server decides whether the
// caller may order for them and whether that person is eligible for what is in
// the basket — this page does not pre-judge either, because it would have to
// guess at rules the release carries.
async function order() {
  if (!state.basket.size) return;
  // Every form is asked whether it is complete before anything is sent. The form
  // runtime decides that, against the schema's own rules — refusing here rather
  // than letting the order go keeps what was typed on screen instead of losing it
  // to a round trip that fails somewhere else.
  state.configError = '';
  for (const [itemID, form] of mounted) {
    let errors;
    try { ({ errors } = form.submit()); } catch { continue; }
    if (errors && Object.keys(errors).length) {
      state.configError = itemID;
      state.configTaken = false;
      render();
      return;
    }
  }
  // And whether a name somebody is about to take is known to be taken already. Only a
  // definite "taken" stops the order: a check that could not run is the provisioning
  // process's to repeat, not a reason to refuse.
  for (const [itemID, watch] of availability) {
    if (watch.taken().length) {
      state.configError = itemID;
      state.configTaken = true;
      render();
      return;
    }
  }
  harvest();

  state.busy = true;
  state.error = '';
  render();
  try {
    const rel = state.release || {};
    const chosen = [];
    const seen = new Set();
    const add = (id) => {
      if (seen.has(id)) return;
      seen.add(id);
      chosen.push({ id });
      for (const p of (rel.includes || {})[id] || []) add(p);
    };
    for (const id of state.basket) add(id);
    const config = answersFor(rel, chosen);
    // Only for what is actually being ordered. A choice left over from a product
    // that was taken out again would be refused by the server as an answer about
    // something the order does not carry — correctly, and for nothing.
    const variants = {};
    for (const c of chosen) {
      const taken = state.variants[c.id] || [];
      if (taken.length) variants[c.id] = [...taken];
    }

    // An order names one release (ADR-0312): a basket from several catalogues is
    // placed as one order per release, each with its own products and what they are
    // made of, their answers and their shapes.
    const byRelease = new Map();
    for (const id of state.basket) {
      const rid = (state.releaseOf || {})[id] || state.release.id;
      if (!byRelease.has(rid)) byRelease.set(rid, []);
      byRelease.get(rid).push(id);
    }
    for (const [rid, ids] of byRelease) {
      const part = new Set();
      const walk = (id) => {
        if (part.has(id)) return;
        part.add(id);
        for (const p of (rel.includes || {})[id] || []) walk(p);
      };
      ids.forEach(walk);
      const partConfig = Object.fromEntries(Object.entries(config).filter(([id]) => part.has(id)));
      const partVariants = Object.fromEntries(Object.entries(variants).filter(([id]) => part.has(id)));
      await api('/api/v1/orders', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          releaseId: rid,
          items: ids,
          ...(state.forWhom.trim() ? { recipient: state.forWhom.trim() } : {}),
          ...(Object.keys(partConfig).length ? { config: partConfig } : {}),
          ...(Object.keys(partVariants).length ? { variants: partVariants } : {}),
        }),
      });
      // Placed: out of the basket, so a failure on the next release does not offer
      // to order these a second time.
      ids.forEach((id) => state.basket.delete(id));
    }
    state.basket.clear();
    state.chosen.clear();
    state.config = {};
    state.variants = {};
    state.configError = '';
    state.inBasket = false;
    state.view = 'services';
    await load();
  } catch (e) {
    state.error = `${t('portal.failed')} ${e.message}`;
  } finally {
    state.busy = false;
    render();
  }
}

function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    // A nullish or false value means "do not set this attribute". setAttribute has
    // no falsy handling of its own, so `disabled: busy ? 'disabled' : null` would
    // render disabled="null" — which a browser reads as disabled, permanently.
    // This page spreads a conditional object instead and so never hit it; the
    // guard is here so the next conditional attribute written the obvious way
    // works.
    if (v == null || v === false) continue;
    if (k === 'class') node.className = v;
    else if (k.startsWith('on')) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v);
  }
  for (const c of children.flat()) {
    if (c == null || c === false) continue;
    node.append(c.nodeType ? c : document.createTextNode(String(c)));
  }
  return node;
}

// heldPill marks what the person already has, with the day it started.
//
// It marks and does not disable. A card orders a product *and* whatever options
// are ticked under it, so a bundle somebody already holds may still have an
// option they do not — and a button greyed out for the whole card would make that
// option unreachable. The server does the deciding: an item already held and not
// repeatable is ordered as a skipped line, which says "you asked, you had it"
// rather than silently dropping the request.
//
// An item the catalogue marks repeatable gets no pill even when it is held:
// holding a second licence is the ordinary case there, and a mark that means
// nothing trains people to ignore the mark.
function heldPill(item) {
  if (!item || item.multipleAllowed) return null;
  const since = state.held.get(item.id);
  if (since == null) return null;
  return el('p', { class: 'pill ok' },
    `${t('portal.held')} — ${t('portal.held.since')} `
    + new Date(since / 1e6).toLocaleDateString(locale));
}

// --- The cascade -------------------------------------------------------------

// cell renders one row of a column: an optional toggle, the label, and whatever
// sits at the right edge.
function cell(opts) {
  const o = opts || {};
  // Three slots and the rule that tells them apart: lead and trail hold controls,
  // meta holds text about the row. A control has a fixed size and must not shrink;
  // text has no size of its own and must. Putting text in the trail gave it the
  // control's promise never to give width back, which is exactly what starved the
  // name beside it.
  //
  // The trail is wrapped here rather than by each caller. Every icon in it already
  // refuses to shrink, but an unstyled span is a flex item that may, and its
  // contents are inline boxes that wrap inside it — so in a narrow column the star,
  // the +/- and the "i" broke onto a second line and one row read as two.
  //
  // A rule applied per caller is a rule the next caller forgets, and there are
  // seven of them. Wrapping here means a trail cannot be built without it. The
  // wrapper takes an array as readily as a node, because el flattens its children.
  return el('div', { class: 'cell' },
    o.lead || null,
    // The name, and under it whatever describes the row rather than acts on it.
    //
    // They are one flex item and not two, because what may shrink is the pair: a
    // name and its price are both text about the same thing, and putting the price
    // beside the trail's icons made it a sibling that refused to give width back.
    // In a 220px column that left the name a few pixels and it wrapped one letter
    // per line — a row that read as a vertical alphabet.
    el('span', { class: 'body' },
      // A reference's name is the link to its portal (ADR-0569, amendment of
      // 2026-12-02): a real link into a new tab, so the browser shows where it
      // leads, rather than a button that opens a column it has nothing in.
      o.link
        ? el('a', {
          class: 'label ref-label', href: o.link.href, target: '_blank', rel: 'noopener noreferrer',
          title: o.link.title, 'aria-label': o.link.label,
        }, o.text)
        : o.onOpen
          ? el('button', {
            class: o.open ? 'label on' : 'label',
            onclick: o.onOpen,
          }, o.text)
          : el('span', { class: 'label' }, o.text),
      o.meta ? el('span', { class: 'meta' }, o.meta) : null),
    o.trail ? el('span', { class: 'trail' }, o.trail) : null);
}

// --- When a product may be ordered -------------------------------------------
//
// The server is the gate (ADR-0397): a rule enforced
// only where it is displayed is a rule every other caller walks past. This is the
// courtesy half — a basket that cannot be submitted is the control-that-fails, and
// filling one to be refused at the end teaches somebody the page is broken.
//
// Shown and disabled rather than hidden, which is the same choice the integral
// part beside it makes. A product whose window has not opened is exactly the case
// the field exists for — a catalogue published ahead of the date it opens — so
// hiding it would remove the one thing somebody wants to know, which is when.

// windowOf reads an item's window, tolerating a release published before the
// shop read the field.
function windowOf(item) {
  const w = (item || {}).lifecycle || {};
  return { from: Number(w.from) || 0, until: Number(w.until) || 0 };
}

// orderableNow reports whether this moment is inside the item's window. Both sides
// are inclusive and zero is unbounded, exactly as the server reads them — two
// readings of one rule that disagreed would be a shop offering what the order is
// refused for, which is the failure this pairing exists to prevent.
function orderableNow(item, at) {
  const w = windowOf(item);
  const now = at == null ? Date.now() * 1e6 : at;
  if (w.from && now < w.from) return false;
  if (w.until && now > w.until) return false;
  return true;
}

// windowNote is what a row says about its own window, or null where there is
// nothing to say — which is the ordinary product.
function windowNote(item) {
  const w = windowOf(item);
  if (!w.from && !w.until) return null;
  const day = (ns) => new Date(ns / 1e6).toLocaleDateString(locale);
  if (!orderableNow(item)) {
    return w.from && Date.now() * 1e6 < w.from
      ? `${t('window.later')} ${day(w.from)}`
      : `${t('window.over')} ${day(w.until)}`;
  }
  // Inside the window and about to leave it: the one case where somebody reading
  // an orderable row still needs the date.
  return w.until ? `${t('window.until')} ${day(w.until)}` : null;
}

// --- References (ADR-0569) ---------------------------------------------------
//
// A reference is an entry obtained in another portal. The shop lists it where a
// person looks for it — the cascade, the tiles, the search — and opens it instead of
// putting it in a basket: it is never ordered here, and the server refuses an order
// that names one.

function isReference(item) { return !!item && item.kind === 'reference'; }

// referenceTarget is the address a reference opens in the language this page is
// read in, or null where the release carries none the shop may open.
//
// The server stores and publishes only absolute https addresses without user
// information. It is checked again here because this is where an address becomes
// an href, and a page that trusted whatever it was handed would open whatever an
// older release or another writer put there.
function referenceTarget(item) {
  const ref = (item && item.reference) || {};
  const raw = pickText(ref.urls || {}, locale) || ref.url || '';
  try {
    const u = new URL(raw);
    if (u.protocol !== 'https:' || !u.hostname || u.username || u.password) return null;
    return u;
  } catch {
    return null;
  }
}

// referenceLink is the way to the portal: a link rather than a button, so the
// browser shows where it leads, with the host beside the words, and a new window
// without an opener or a referrer. compact draws it at the size of a row's controls.
function referenceLink(item, compact) {
  const u = referenceTarget(item);
  // Nothing to open: a row already says what the item is (referenceMark), and a
  // panel says it once more rather than drawing a control that leads nowhere.
  if (!u) return compact ? null : el('span', { class: 'muted' }, t('ref.mark'));
  const label = `${t('ref.open')} (${u.hostname})`;
  return el('a', {
    class: compact ? 'sq ref-open' : 'ref-open ref-button',
    href: u.href, target: '_blank', rel: 'noopener noreferrer',
    title: label, 'aria-label': label,
  }, compact ? '\u2197' : [`${t('ref.open')} \u2197`, el('span', { class: 'ref-host' }, u.hostname)]);
}

// referenceCellLink is what cell() needs to draw a reference's name as the link to
// its portal, or null where the shop may not open its address — the name then stays
// what it is for every other row.
function referenceCellLink(item) {
  if (!isReference(item)) return null;
  const u = referenceTarget(item);
  if (!u) return null;
  const name = textOf(item.texts, item.id);
  return {
    href: u.href,
    title: `${t('ref.open')} (${u.hostname}) \u2013 ${t('ref.newTab')}`,
    label: `${name}: ${t('ref.open')} (${u.hostname}), ${t('ref.newTab')}`,
  };
}

// referenceMark is what a row says about a reference: that it leads elsewhere, and
// where.
function referenceMark(item) {
  const u = referenceTarget(item);
  return el('span', { class: 'ref-mark' }, u ? `${t('ref.mark')} \u00b7 ${u.hostname}` : t('ref.mark'));
}

// toggle renders the mockups' square −/+ control.
//
// Integral parts get a disabled "−": they are in, and they cannot be taken out.
// Showing them greyed rather than hiding the control keeps the column readable
// as a decomposition — the point of the screen — while saying they are not a
// choice.
function toggle(release, id, integral) {
  // A reference is opened, never put in a basket — whoever is reading, signed in
  // or not, may follow it.
  const ref = itemsById(release)[id];
  if (isReference(ref)) return referenceLink(ref, true);
  const inIt = inBasketNow(release, id);
  // A basket that cannot be submitted is the control-that-fails this mode is
  // meant to avoid: filling one and finding no way out teaches somebody the page
  // is broken. Shown disabled rather than hidden, for the reason an integral part
  // is — the column stays readable as a decomposition, which is what the mode is
  // for (ADR-0377).
  if (!state.canOrder) {
    return el('button', {
      class: 'sq', disabled: 'disabled', title: t('noid.title'),
      'aria-label': t('noid.title'), 'data-icon': 'cart',
    }, svgIcon('cart'));
  }
  // An integral part missing from a bundle this person holds is the exception: it
  // is offered on its own — unless a bundle in the basket brings it anyway.
  const missing = integral && missingPart(release, id) && !carriedByChoice(release, id);
  if (integral && !missing) {
    return el('button', {
      class: 'sq', disabled: 'disabled', title: t('note.included'),
      'aria-label': t('note.included'), 'data-icon': 'cart-off',
    }, svgIcon('cart-off'));
  }
  // Outside its window. The title carries the date rather than a bare "no",
  // because the date is the whole of what somebody does next: come back, or stop
  // looking.
  const item = itemsById(release)[id];
  const shut = windowNote(item);
  if (!orderableNow(item)) {
    return el('button', {
      class: 'sq', disabled: 'disabled', title: shut || '', 'aria-label': shut || t('act.add'),
      'data-icon': 'cart',
    }, svgIcon('cart'));
  }
  return el('button', {
    class: 'sq',
    'aria-pressed': inIt ? 'true' : 'false',
    // The cart adds; once chosen, the struck-through cart takes it out again.
    title: inIt ? t('act.remove') : (missing ? t('note.missingPart') : t('act.add')),
    'aria-label': inIt ? t('act.remove') : (missing ? t('note.missingPart') : t('act.add')),
    'data-icon': inIt ? 'cart-off' : 'cart',
    onclick: () => {
      if (state.basket.has(id)) state.basket.delete(id); else state.basket.add(id);
      render();
    },
  }, svgIcon(inIt ? 'cart-off' : 'cart'));
}

// ICONS are the shop's drawn signs — the heart that marks a favourite, the cart
// that puts something in the basket and the struck-through one that takes it out,
// the "i" that opens what a product is —
// as SVG on a 24-unit grid, drawn after the shop's icon set. They are stroked in
// currentColor, so they are the shop's main colour (--accent, which a catalogue
// theme sets) without a colour of their own; the heart of a favourite is filled.
const ICONS = {
  heart: [['path', { d: 'M12 20.6C6.2 17 2.6 13.4 2.6 8.7C2.6 5.3 4.9 2.9 7.8 2.9C9.9 2.9 11.5 4.5 12 7.5C12.5 4.5 14.1 2.9 16.2 2.9C19.1 2.9 21.4 5.3 21.4 8.7C21.4 13.4 17.8 17 12 20.6Z' }]],
  cart: [
    ['path', { d: 'M0.8 2.4H4.9L8 18H20.7' }],
    ['path', { d: 'M5.5 4.8H23.2L21.2 14H7.3' }],
    ['circle', { cx: '9.2', cy: '20', r: '1.7' }],
    ['circle', { cx: '19.6', cy: '20', r: '1.7' }],
  ],
  // The cart struck through: what is in the basket comes out again, or — disabled —
  // cannot, because something chosen always carries it.
  'cart-off': [
    ['path', { d: 'M0.8 2.4H4.9L8 18H20.7' }],
    ['path', { d: 'M5.5 4.8H23.2L21.2 14H7.3' }],
    ['circle', { cx: '9.2', cy: '20', r: '1.7' }],
    ['circle', { cx: '19.6', cy: '20', r: '1.7' }],
    // A wider stroke in the button's own colour under the slash cuts the cart's
    // lines where it crosses them, so the strike reads at fifteen pixels.
    ['path', { d: 'M2.5 0.8L22.5 23.2', class: 'cut' }],
    ['path', { d: 'M2.5 0.8L22.5 23.2' }],
  ],
  // A plain "i", without the ring it was drawn in: a filled dot and a stem.
  info: [
    ['circle', { cx: '12', cy: '4.6', r: '2.2', class: 'solid' }],
    ['path', { d: 'M12 10.2V20.8', class: 'stem' }],
  ],
};

// svgIcon draws one of ICONS. It is hidden from assistive technology: the button it
// sits in carries the name.
function svgIcon(kind, filled) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('focusable', 'false');
  if (filled) svg.setAttribute('class', 'filled');
  for (const [tag, attrs] of ICONS[kind]) {
    const part = document.createElementNS(ns, tag);
    for (const [k, v] of Object.entries(attrs)) part.setAttribute(k, v);
    svg.append(part);
  }
  return svg;
}

// infoButton is the "i" the mockups put at the right edge of the service column,
// and which now sits at the right edge of every column that carries a product.
//
// It was drawn on services alone, which made the catalogue the only place on this
// page where a bundle could not be opened. The panel already worked for one:
// picking a bundle out of the search opens it, and the services view has carried
// the button on all four levels since it was built. So a maintainer could write a
// price onto a bundle, see it in "my services", find it through the search — and
// not reach it from the column the bundle lives in.
function infoButton(id) {
  return el('button', {
    class: 'sq info',
    'data-icon': 'info',
    'aria-label': t('info.title'),
    onclick: () => {
      state.info = state.info === id ? '' : id;
      render();
      focusInfoDialog();
    },
  }, svgIcon('info'));
}

// focusInfoDialog moves the focus into an open dialog, so a keyboard user lands
// in it and Escape and Tab act on it rather than on the page behind.
function focusInfoDialog() {
  const b = document.querySelector('.info-dialog .info-close');
  if (b) b.focus();
}

// infoPanel is what the "i" opens: what the catalogue actually knows about a
// service. It says nothing the release does not carry — a panel that padded
// itself out with invented detail would be worse than no panel.
function infoPanel(rel, item) {
  const kind = item.approval && item.approval.kind && item.approval.kind !== 'none'
    ? item.approval.kind : t('info.none');
  // What the product carries, in two groups that are never merged: one is a
  // consequence of ordering it and cannot be dropped, the other an offer standing
  // beside it (ADR-0312). A single list would tell
  // somebody they are buying three phone cases.
  //
  // This is not the panel branching on which column was clicked — a product with
  // no parts simply has two empty lists and shows neither line. It reads the same
  // two fields for everything, which is why the panel stays one thing.
  // A reference says what it is and where it leads, and nothing about ordering:
  // no price, approval or repeatability, because none of them exists here.
  if (isReference(item)) {
    return el('div', { class: 'card' },
      el('h3', {}, textOf(item.texts, item.id)),
      productPicture(item.id),
      descriptionView(item),
      el('p', { class: 'muted' }, t('ref.note')),
      referenceLink(item, false));
  }
  const carried = namesOf(rel, (((rel || {}).includes || {})[item.id]) || []);
  const offered = namesOf(rel, (((rel || {}).options || {})[item.id]) || []);
  // A product with parts opens as its fact sheet instead.
  if (carried.length || offered.length) return factsheet(rel, item);
  return el('div', { class: 'card' },
    el('h3', {}, textOf(item.texts, item.id)),
    productPicture(item.id),
    // Above the ordering facts and not muted, because it is the one thing on this
    // card written for the person deciding rather than about the transaction.
    // Absent entirely where there is none — an empty paragraph would leave a gap
    // that reads as something that failed to load.
    descriptionView(item),
    el('p', { class: 'muted' }, `${t('info.id')}: ${item.id}`),
    // As the catalogue wrote it, never reformatted. A price here is a sentence
    // somebody chose — "CHF 1'200.–", "im Grundpaket enthalten" — and a page that
    // parsed it into a number would be inventing the money model the catalogue
    // deliberately does not have (ADR-0361).
    el('p', { class: 'muted' },
      `${t('info.price')}: ${item.price ? item.price : t('price.none')}`),
    el('p', { class: 'muted' }, `${t('info.approval')}: ${kind}`),
    el('p', { class: 'muted' },
      `${t('info.repeatable')}: ${item.multipleAllowed ? t('info.yes') : t('info.no')}`),
    // The window, where there is one. Beside the price and the approval rather
    // than as a pill, because it is a fact about the product and not about this
    // person: "orderable until the 31st" is true for everybody reading it.
    windowNote(item)
      ? el('p', { class: 'muted' }, windowNote(item)) : null,
    heldPill(item));
}

// infoDialog shows the panel as a dialog over the page instead of below it.
//
// Below the columns it landed under the last row, so in a catalogue of many
// products the description somebody asked for appeared a screen further down,
// out of sight of the "i" they pressed. Over the page it opens where they are
// looking. It closes on its button, a click beside it and Escape, and the page
// behind it does not scroll while it is open.
function infoDialog(rel, item) {
  const close = () => { state.info = ''; render(); };
  return el('div', {
    class: 'info-backdrop',
    onclick: (e) => { if (e.target === e.currentTarget) close(); },
  },
  el('div', {
    class: 'info-dialog',
    role: 'dialog',
    'aria-modal': 'true',
    'aria-label': textOf(item.texts, item.id),
  },
  el('button', { class: 'sq info-close', 'aria-label': t('info.close'), onclick: close }, '\u00d7'),
  infoPanel(rel, item)));
}

// offeringParts are the parts of a market offering the release carries, in one of the
// two groups (ADR-0312): `includes` comes with it, `options` stands beside it.
function offeringParts(rel, item, group) {
  const by = itemsById(rel || {});
  return ((((rel || {})[group]) || {})[item.id] || []).filter((id) => by[id]).map((id) => by[id]);
}

// factsheet is what the "i" of a market offering opens: the offering and every
// service it is assembled from, each with its own description, in the order a
// reader deciding on it asks — what the offering is, what always comes with it,
// what can be added. It is written to be copied or printed and handed on, so it
// says nothing the release does not carry, as the panel does not.
// ownRelease is the release a product was taken from (state.releaseOf), not the
// merged one the page reads (ADR-0522). The merged release carries the id, date and
// catalogue of the highest-ranked catalogue, so a fact sheet that named those for
// a product of another catalogue printed somebody else's mark and a release the
// product is not in. The parts and every map keyed by product already come from
// the product's own release; only these three fields need it.
function ownRelease(rel, item) {
  const id = (state.releaseOf || {})[item.id];
  return (id && (state.newest || []).find((r) => r.id === id)) || rel;
}

function factsheet(rel, item) {
  const included = offeringParts(rel, item, 'includes');
  const optional = offeringParts(rel, item, 'options');
  const kind = item.approval && item.approval.kind && item.approval.kind !== 'none'
    ? item.approval.kind : t('info.none');
  const part = (p) => el('div', { class: 'factsheet-part' },
    el('h5', {}, textOf(p.texts, p.id)),
    descriptionView(p, t('factsheet.noDescription')));
  const section = (title, body) => el('section', { class: 'factsheet-section' }, el('h4', {}, title), body);
  const copied = el('span', { class: 'muted factsheet-copied', role: 'status' });
  // The mark of the catalogue the product comes from, so a printed sheet says whose
  // it is — with several catalogues not necessarily the one the page header wears
  // (#1755). It removes itself where that catalogue has none.
  const own = ownRelease(rel, item);
  const catalogId = (own && own.catalogId) || (state.catalog && state.catalog.id) || '';
  const logo = catalogId ? el('img', {
    class: 'factsheet-logo', alt: '', 'aria-hidden': 'true',
    src: `/api/v1/catalogs/${encodeURIComponent(catalogId)}/logo`,
  }) : null;
  if (logo) logo.addEventListener('error', () => logo.remove());
  // Which release the sheet describes: a printed sheet outlives the screen it was
  // printed from, and the catalogue goes on changing.
  const version = own && own.id
    ? `${t('factsheet.version')}: ${own.createdAt ? new Date(own.createdAt / 1e6).toLocaleDateString(locale) : ''}${
      own.createdAt ? ' \u00b7 ' : ''}${own.id}`
    : '';
  return el('div', { class: 'card factsheet' },
    el('div', { class: 'factsheet-head' },
      el('h3', {}, textOf(item.texts, item.id)),
      logo),
    version ? el('p', { class: 'muted factsheet-version' }, version) : null,
    el('div', { class: 'factsheet-actions' },
      el('button', {
        type: 'button',
        class: 'secondary',
        onclick: async () => {
          copied.textContent = (await copyText(factsheetText(rel, item))) ? t('factsheet.copied') : t('factsheet.copyFailed');
        },
      }, t('factsheet.copy')),
      el('button', { type: 'button', class: 'secondary', onclick: printFactsheet }, t('factsheet.print')),
      copied),
    productPicture(item.id),
    section(t('factsheet.offering'), [descriptionView(item, t('factsheet.noDescription'))]),
    included.length ? section(t('factsheet.included'), included.map(part)) : null,
    optional.length ? section(t('factsheet.optional'), optional.map(part)) : null,
    el('section', { class: 'factsheet-facts' },
      el('p', { class: 'muted' }, `${t('info.id')}: ${item.id}`),
      el('p', { class: 'muted' }, `${t('info.price')}: ${item.price ? item.price : t('price.none')}`),
      el('p', { class: 'muted' }, `${t('info.approval')}: ${kind}`),
      el('p', { class: 'muted' },
        `${t('info.repeatable')}: ${item.multipleAllowed ? t('info.yes') : t('info.no')}`),
      windowNote(item) ? el('p', { class: 'muted' }, windowNote(item)) : null,
      heldPill(item)));
}

// factsheetText is the fact sheet as plain text, for the clipboard: the same
// sections in the same order, a service's name above its description.
function factsheetText(rel, item) {
  const lines = [textOf(item.texts, item.id), ''];
  const own = ownRelease(rel, item);
  if (own && own.id) {
    lines.push(`${t('factsheet.version')}: ${own.createdAt ? `${new Date(own.createdAt / 1e6).toLocaleDateString(locale)} \u00b7 ` : ''}${own.id}`, '');
  }
  const block = (title, parts) => {
    if (!parts.length) return;
    lines.push(title, '');
    for (const p of parts) {
      lines.push(textOf(p.texts, p.id), descriptionText(p) || t('factsheet.noDescription'), '');
    }
  };
  lines.push(t('factsheet.offering'), '', descriptionText(item) || t('factsheet.noDescription'), '');
  block(t('factsheet.included'), offeringParts(rel, item, 'includes'));
  block(t('factsheet.optional'), offeringParts(rel, item, 'options'));
  lines.push(`${t('info.price')}: ${item.price ? item.price : t('price.none')}`);
  return lines.join('\n').trim() + '\n';
}

// copyText puts text on the clipboard, falling back to a selection the browser
// copies where the clipboard API is not offered (a page not served over https).
async function copyText(text) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch (_) { /* fall back below */ }
  const area = el('textarea', { readonly: 'readonly', style: 'position:fixed;left:-9999px;top:0' });
  area.value = text;
  document.body.append(area);
  area.select();
  let ok = false;
  try { ok = document.execCommand('copy'); } catch (_) { ok = false; }
  area.remove();
  return ok;
}

// printFactsheet prints the fact sheet alone: the page behind the dialog, the
// dialog's own buttons and the backdrop stay off the paper (shop.html, @media print).
function printFactsheet() {
  document.body.classList.add('printing-factsheet');
  const done = () => {
    document.body.classList.remove('printing-factsheet');
    window.removeEventListener('afterprint', done);
  };
  window.addEventListener('afterprint', done);
  window.print();
}

// productPicture is the product as it looks, where the catalogue has a picture of
// it (ADR-0391).
//
// Asked for by rendering it and not by asking first whether one exists. A product
// without a picture is the ordinary case and answers 404, which is the browser's
// own cheapest "no" — a probe request per row would double the calls to learn what
// the image request learns anyway. The element removes itself when the answer is
// that 404, so a product with no picture leaves no broken-image icon and no gap.
//
// No width or height attribute: the server does not resize what was uploaded, and
// the Console scales a photograph only to about three times what this draws
// (ADR-0391, amended), so the page bounds it in CSS and the image keeps its own
// shape.
function productPicture(id) {
  return el('img', {
    class: 'picture',
    src: `/api/v1/catalog-products/${encodeURIComponent(id)}/picture`,
    alt: '',
    onerror: (e) => { e.target.remove(); },
  });
}

// namesOf turns part ids into the names the catalogue wrote for them.
//
// An id the release does not carry is dropped rather than printed raw: this is
// read by somebody deciding what to order, and `iphone-18-huelle-clear` in a list
// of names reads as the page having broken.
function namesOf(rel, ids) {
  const by = itemsById(rel || {});
  return (ids || []).filter((id) => by[id]).map((id) => textOf(by[id].texts, id));
}

// star marks or unmarks one product.
//
// It writes through to the server and takes the answer as the new truth rather
// than toggling locally and hoping: a favourites list is the one thing on this
// page a second tab can be changing at the same time, and the route answers with
// the whole list precisely so this does not have to guess.
async function star(id) {
  const marked = state.favourites.has(id);
  // Painted before the request, so a star responds to the press. The answer
  // replaces it either way, so a failure corrects it rather than leaving a lie.
  if (marked) state.favourites.delete(id); else state.favourites.add(id);
  render();
  try {
    const out = await api(`/api/v1/shop/favourites/${encodeURIComponent(id)}`,
      { method: marked ? 'DELETE' : 'PUT' });
    state.favourites = new Set((out && out.itemIds) || []);
  } catch (e) {
    // Put it back and say what happened. A star that silently returned to where
    // it was is the kind of small wrongness somebody stops trusting the page over.
    if (marked) state.favourites.add(id); else state.favourites.delete(id);
    state.error = `${t('portal.failed')} ${e.message}`;
  }
  render();
}

// starButton is the affordance the row carries.
function starButton(id) {
  // A favourite belongs to an account. With nobody signed in there is nobody to
  // hold one, and the route says so — so the mark is not offered rather than
  // offered and refused.
  if (!state.canOrder) return el('span', {});
  const on = state.favourites.has(id);
  return el('button', {
    class: 'sq',
    'aria-pressed': on ? 'true' : 'false',
    'aria-label': t(on ? 'fav.clear' : 'fav.mark'),
    title: t(on ? 'fav.clear' : 'fav.mark'),
    'data-icon': 'heart',
    onclick: () => star(id),
  }, svgIcon('heart', on));
}

// keepFavourites narrows a column when the favourites filter is on.
//
// A whole is kept when it is marked *or* when something under it is: hiding a
// bundle whose service somebody starred would hide the way to reach the star.
function keepFavourites(rel, entries) {
  if (!state.favouritesOnly) return entries;
  return entries.filter((e) => state.favourites.has(e.id)
    || [...state.favourites].some((f) => carriedBy(rel, e.id, f)));
}

// --- Finding a service ------------------------------------------------------
//
// A search is not a fifth column. A cascade is for *browsing* — it shows what a
// thing is part of — and a search is for *finding*, where the person does not
// know which level the thing sits at. Filtering the four columns would leave a
// match three clicks deep with nothing on screen to say it was there.
//
// So while a query is set the cascade is replaced by a flat list, and each hit
// carries the path it sits on, so the answer says both *what* and *where*.

// searchable is every word one item can be found by.
//
// Every locale's text, not just the one being rendered: a person reading a German
// catalogue may well type the English name, and hiding a product from somebody
// who typed a word the catalogue itself carries would be the search failing at
// the one job it has.
function searchable(item) {
  return [
    item.id,
    ...Object.values(item.texts || {}),
    ...(item.keywords || []),
  ].join(' ').toLowerCase();
}

// pathTo names where an item sits, outermost first. One level is enough for the
// screen: "in Productivity Enabling" tells somebody which branch to open, and the
// full chain rendered as prose would be a worse answer to the same question.
function pathTo(rel, by, id) {
  for (const [whole, parts] of Object.entries(rel.includes || {})) {
    if ((parts || []).includes(id)) return textOf((by[whole] || {}).texts, whole);
  }
  for (const [whole, parts] of Object.entries(rel.options || {})) {
    if ((parts || []).includes(id)) return textOf((by[whole] || {}).texts, whole);
  }
  return '';
}

function searchHits(rel) {
  const q = state.query.trim().toLowerCase();
  if (!q) return [];
  // Every word must appear somewhere, so "vpn zugang" narrows rather than widens.
  // A search that grew its answer as somebody typed more would be teaching them
  // to type less.
  const words = q.split(/\s+/);
  return (rel.items || []).filter((it) => {
    const hay = searchable(it);
    return words.every((w) => hay.includes(w));
  });
}

// renderSearch is the flat answer.
function renderSearch(rel, by) {
  const hits = searchHits(rel);
  if (!hits.length) {
    return el('div', { class: 'empty' }, el('p', {}, t('find.none')));
  }
  return el('div', { class: 'cascade' },
    el('div', { class: 'col', style: 'grid-column: 1 / -1' },
      el('div', { class: 'colhead' }, `${hits.length} ${t('find.hits')}`),
      hits.map((it) => {
        const where = pathTo(rel, by, it.id);
        return cell({
          text: textOf(it.texts, it.id),
          link: referenceCellLink(it),
          // Choosing a hit takes the person to where it lives, rather than
          // ordering it from a list that does not show what it comes with.
          onOpen: () => {
            state.query = '';
            // The product it belongs to, and the two headings that product writes
            // on itself — a hit opened under the wrong heading would be a cascade
            // showing a column its own selection excludes.
            const root = rootOf(rel, it.id);
            const item = by[root] || {};
            state.category = (item.category || '').trim();
            state.group = (item.productGroup || '').trim();
            state.offering = root;
            state.info = it.id;
            state.step = 3;
            render();
          },
          lead: [starButton(it.id), cellIcon(it)],
          meta: [
            isReference(it) ? referenceMark(it) : null,
            where ? el('span', {}, `${t('find.where')} ${where}`) : null,
          ],
          trail: isReference(it) ? referenceLink(it, true) : null,
        });
      })));
}

// rootOf is the product an item belongs to — itself, where nothing contains it.
//
// Walks all the way up rather than one or two steps: the cascade's third column is
// the product and its fourth is everything behind that product at any depth, so a
// hit three edges down still opens under the product it is part of. Cycle-safe,
// because a release is authored and a cycle is a thing somebody can draw.
function rootOf(rel, id) {
  const seen = new Set();
  let at = id;
  for (;;) {
    const up = parentIn(rel, at);
    if (!up || seen.has(up)) return at;
    seen.add(up);
    at = up;
  }
}

function renderCatalogue() {
  if (state.catalog && state.release && tileLayout()) return renderTiles();
  if (!state.catalog) {
    return el('div', { class: 'empty' },
      el('p', {}, t('portal.none')),
      el('p', { class: 'muted' }, t('portal.none.hint')));
  }
  if (!state.release || !(state.release.items || []).length) {
    return el('div', { class: 'empty' }, el('p', {}, t('portal.empty')));
  }

  const rel = state.release;
  const by = itemsById(rel);
  const { offerings, services } = levelsOf(rel);
  const name = (id) => textOf((by[id] || {}).texts, id);

  // Kategorie. The headings the products themselves carry
  // (ADR-0360), with "all" above them so
  // the column is never a dead end.
  const headings = categoriesOf(rel);
  // Choosing anywhere in the chain clears everything to its right: a column still
  // showing what the one before it no longer selects is a screen contradicting
  // itself.
  const clearBelow = (level) => {
    if (level <= 0) state.group = null;
    if (level <= 1) state.offering = '';
    state.info = '';
  };
  const category = el('div', { class: 'col' },
    el('div', { class: 'colhead' }, t('col.category')),
    cell({
      text: t('cat.all'),
      open: state.category === null,
      onOpen: () => { state.category = null; clearBelow(0); state.step = 1; render(); },
    }),
    headings.map((h) => cell({
      text: h.text || t('cat.none'),
      open: state.category === h.key,
      onOpen: () => {
        state.category = state.category === h.key ? null : h.key;
        clearBelow(0);
        state.step = 1;
        render();
      },
    })));

  // Produktgruppe, in the column the Bundle level used to hold. It is an attribute
  // the product writes on itself, like the heading to its left — so this column is
  // read off the products under that heading and not off the containment graph,
  // which is what the two columns to the right are read off.
  const groups = groupsOf(rel);
  const groupCol = el('div', { class: 'col' },
    el('div', { class: 'colhead' }, t('col.group')),
    cell({
      text: t('group.all'),
      open: state.group === null,
      onOpen: () => { state.group = null; clearBelow(1); state.step = 2; render(); },
    }),
    groups.map((g) => cell({
      text: g.text || t('group.none'),
      open: state.group === g.key,
      onOpen: () => {
        state.group = state.group === g.key ? null : g.key;
        clearBelow(1);
        state.step = 2;
        render();
      },
    })));

  // Produkt — the Marktleistung. Every root is one, with or without parts: it is
  // what holds the orchestration, and what stands behind it are the services that
  // are actually provisioned.
  const offeringCol = el('div', { class: 'col' },
    el('div', { class: 'colhead' }, t('col.offering')),
    keepFavourites(rel, offerings).map((o) => cell({
      lead: cellIcon(by[o.id] || o),
      text: name(o.id),
      link: referenceCellLink(by[o.id]),
      open: state.offering === o.id,
      onOpen: () => {
        state.offering = state.offering === o.id ? '' : o.id;
        state.info = '';
        // Only a product chosen has services to show; taking the choice back
        // leaves a narrow screen on the products it was picked from.
        state.step = state.offering ? 3 : 2;
        render();
      },
      meta: isReference(by[o.id]) ? referenceMark(by[o.id]) : null,
      trail: [starButton(o.id), toggle(rel, o.id, o.integral), infoButton(o.id)],
    })));

  const serviceCol = el('div', { class: 'col' },
    el('div', { class: 'colhead' }, t('col.service')),
    keepFavourites(rel, services).map((sv) => cell({
      text: name(sv.id),
      lead: [toggle(rel, sv.id, sv.integral), cellIcon(by[sv.id] || sv)],
      trail: [starButton(sv.id), infoButton(sv.id)],
    })));

  // Favourites this catalogue does not carry. Counted rather than hidden in
  // silence: a mark that stopped appearing with no word looks like the page lost
  // it, and the person cannot tell that from a catalogue that moved under them.
  const unresolved = [...state.favourites].filter((id) => !by[id]).length;

  // The part of the screen a query replaces. Built as a thunk because typing
  // repaints it without re-rendering the page: re-rendering would replace the
  // search field somebody is typing into, and the caret would jump to the end of
  // the word after every character. This is the same trick the order filters use,
  // for the same reason.
  const body = () => (state.query.trim() !== ''
    ? [renderSearch(rel, by)]
    : [stepper(name, headings, groups),
      el('div', { class: 'cascade', 'data-step': String(state.step) },
        category, groupCol, offeringCol, serviceCol),
      state.info && by[state.info]
        ? infoDialog(rel, by[state.info]) : null]);
  catalogueBody = body;
  catalogueBodyNode = el('div', {}, body());

  return el('div', {},
    el('div', { class: 'favbar' },
      el('input', {
        type: 'search', id: 'find', value: state.query,
        placeholder: t('find.hint'), 'aria-label': t('find.label'),
        oninput: (e) => { state.query = e.target.value; repaintCatalogueBody(); },
      }),
      el('label', {},
        el('input', {
          type: 'checkbox', id: 'fav-only',
          ...(state.favouritesOnly ? { checked: 'checked' } : {}),
          onchange: (e) => { state.favouritesOnly = e.target.checked; render(); },
        }),
        ' ', t('fav.only')),
      state.favouritesOnly && !state.favourites.size
        ? el('span', { class: 'muted' }, t('fav.none')) : null,
      unresolved
        ? el('span', { class: 'muted' }, `${t('fav.unresolved')}: ${unresolved}`) : null),
    catalogueBodyNode);
}

// --- The tile layout (ADR-0525) ---------------------------
//
// A second way to lay the same release out, chosen per catalogue by its theme:
// a start page with a search, the categories as a menu and one row of tiles per
// catalogue the reader reaches, and a page per Marktleistung. The basket, the
// forms and the order are the cascade's own; only the way there differs.

function tileLayout() {
  return ((state.catalog && state.catalog.theme) || {}).layout === 'tiles';
}

// productIcon draws a product's symbol from the shop's icon set, or the default
// one. The outlines are the shop's own module, never anything a catalogue supplied,
// and they are built element by element rather than parsed.
function productIcon(item) {
  const svg = drawIcon((item && item.icon) || '', 1.5);
  return el('span', { class: 'tile-icon' }, svg);
}

// partCount is how many services a Marktleistung brings, included and optional:
// what the tile calls a bundle's elements. A Marktleistung of one service is not
// called a bundle.
// cellIcon is the same symbol at the size of a row of the cascade, so the two
// layouts show one product with one picture.
function cellIcon(item) {
  return el('span', { class: 'cell-icon', 'aria-hidden': 'true' }, drawIcon((item && item.icon) || '', 1.5));
}

function partCount(rel, id) {
  return (((rel.includes || {})[id]) || []).length + (((rel.options || {})[id]) || []).length;
}

function fill(text, n) { return text.replace('{n}', String(n)); }

// referenceTile is a reference's tile: the tile itself is the link, and a click
// opens the portal in a new tab instead of a product page (ADR-0569, amendment of
// 2026-12-02). It says where it leads — the mark and the host — before anybody
// clicks, and the browser shows the address on hover because it is a real link.
// A reference whose address the shop may not open keeps the ordinary tile, whose
// page says what it is and offers no link.
function referenceTile(item) {
  const u = referenceTarget(item);
  if (!u) return null;
  const name = textOf(item.texts, item.id);
  return el('a', {
    class: 'tile ref-tile',
    href: u.href, target: '_blank', rel: 'noopener noreferrer',
    title: `${t('ref.open')} (${u.hostname}) \u2013 ${t('ref.newTab')}`,
    'aria-label': `${name}: ${t('ref.open')} (${u.hostname}), ${t('ref.newTab')}`,
  },
  productIcon(item),
  el('span', { class: 'tile-text' },
    el('span', { class: 'tile-kind' }, t('ref.mark')),
    el('span', { class: 'tile-name' }, name),
    el('span', { class: 'tile-parts' }, `${u.hostname} \u2197`)));
}

function tile(rel, item) {
  if (isReference(item)) {
    const link = referenceTile(item);
    if (link) return link;
  }
  const parts = partCount(rel, item.id);
  return el('button', {
    class: 'tile',
    onclick: () => { state.productPage = item.id; render(); window.scrollTo(0, 0); },
  },
  productIcon(item),
  el('span', { class: 'tile-text' },
    isReference(item) ? el('span', { class: 'tile-kind' }, t('ref.mark')) : null,
    parts > 1 ? el('span', { class: 'tile-kind' }, t('tile.package')) : null,
    el('span', { class: 'tile-name' }, textOf(item.texts, item.id)),
    parts > 1 ? el('span', { class: 'tile-parts' }, fill(t('tile.parts'), parts)) : null));
}

// tileMatches is the start page's filter: the category and product group chosen
// in the menu, and the words typed into the search.
function tileMatches(item) {
  if (!inCategory(item) || !inGroup(item)) return false;
  const q = state.query.trim().toLowerCase();
  return q === '' || searchable(item).includes(q);
}

function renderTiles() {
  const rel = state.release;
  const by = itemsById(rel);
  if (state.productPage && by[state.productPage]) return renderProductPage(rel, by[state.productPage]);

  const headings = categoriesOf(rel);
  const groups = groupsOf(rel);
  const categoryMenu = el('select', {
    class: 'tile-menu', 'aria-label': t('col.category'),
    onchange: (e) => { state.category = e.target.value || null; state.group = null; render(); },
  },
  el('option', { value: '' }, t('tile.categories')),
  headings.map((h) => el('option', {
    value: h.key, ...(state.category === h.key ? { selected: 'selected' } : {}),
  }, h.text || t('cat.none'))));
  const groupMenu = state.category === null ? null : el('select', {
    class: 'tile-menu', 'aria-label': t('col.group'),
    onchange: (e) => { state.group = e.target.value || null; render(); },
  },
  el('option', { value: '' }, t('tile.groups')),
  groups.map((g) => el('option', {
    value: g.key, ...(state.group === g.key ? { selected: 'selected' } : {}),
  }, g.text || t('group.none'))));

  const sections = (state.newest || []).map((r) => {
    const cat = (state.catalogs || []).find((c) => c.id === r.catalogId) || {};
    const offered = products(r).map((i) => by[i.id] || i).filter(tileMatches);
    const open = state.tileSection === r.catalogId;
    const track = el('div', { class: open ? 'tile-grid' : 'tile-track' },
      offered.map((i) => tile(rel, i)));
    return el('section', { class: 'tile-section' },
      el('div', { class: 'tile-head' },
        el('h3', {}, textOf(cat.texts, cat.id || '')),
        offered.length > 8 || open
          ? el('button', {
            class: 'linkish',
            onclick: () => { state.tileSection = open ? '' : r.catalogId; render(); },
          }, open ? t('tile.showLess') : `${fill(t('tile.showAll'), offered.length)} ›`)
          : null),
      offered.length
        ? el('div', { class: 'tile-row' }, track,
          open || offered.length <= 8 ? null : el('button', {
            class: 'tile-next', 'aria-label': t('tile.scroll'),
            onclick: () => track.scrollBy({ left: track.clientWidth, behavior: 'smooth' }),
          }, '›'))
        : el('p', { class: 'muted' }, t('tile.none')));
  });

  return el('div', { class: 'tiles' },
    el('div', { class: 'tile-bar' },
      categoryMenu, groupMenu,
      el('input', {
        type: 'search', id: 'find', class: 'tile-find', value: state.query,
        placeholder: t('tile.find'), 'aria-label': t('find.label'),
        onchange: (e) => { state.query = e.target.value; render(); },
        onkeyup: (e) => { if (e.key === 'Enter') { state.query = e.target.value; render(); } },
      })),
    sections);
}

// renderProductPage is one Marktleistung on a page of its own: what it is, what
// comes with it and what can be added, and who approves it: the description open
// in the wide column, the rest folded beside it. Putting it in the
// basket is the row along the bottom (renderActions), the same row every screen of
// the shop ends in, so the page carries no second button for it. The order
// details are asked in the basket, as in the cascade.
function renderProductPage(rel, item) {
  const back = () => { state.productPage = ''; render(); };
  const included = offeringParts(rel, item, 'includes');
  const optional = offeringParts(rel, item, 'options');
  const approval = item.approval && item.approval.kind && item.approval.kind !== 'none'
    ? item.approval.kind : t('info.none');
  const section = (title, open, ...body) => el('details', {
    class: 'page-section', ...(open ? { open: 'open' } : {}),
  }, el('summary', {}, title), el('div', { class: 'page-body' }, ...body));
  // A part of the Marktleistung, included or optional, opens its own description
  // in the same panel the "i" opens, over the page.
  const partButton = (p) => el('button', {
    class: 'linkish page-part', 'aria-haspopup': 'dialog',
    onclick: () => { state.info = p.id; render(); focusInfoDialog(); },
  }, textOf(p.texts, p.id));
  const by = itemsById(rel);

  return el('div', { class: 'product-page' },
    state.info && by[state.info] ? infoDialog(rel, by[state.info]) : null,
    el('div', { class: 'page-top' },
      // A button, not a link in the corner: the way back to the catalogue is the
      // one thing every reader of this page needs, and a link that small went
      // unseen.
      el('button', { class: 'secondary page-back', onclick: back }, `\u2039 ${t('page.back')}`),
      el('strong', {}, t('page.title')),
      el('span', { class: 'page-fav' }, linkButton(), ' ', starButton(item.id), ' ', t('page.favourite'))),
    el('div', { class: 'page-banner' },
      productIcon(item),
      el('h2', {}, textOf(item.texts, item.id))),
    el('div', { class: 'page-columns' },
      // The product's own description is what the page is for, so it takes the
      // wide column and is open. The facts around it — who it is for, what comes
      // with it, who approves, price — fold in the narrow column beside it, where
      // they take the room of their headings until a reader opens one.
      el('div', { class: 'page-main' },
        // For a reference the way to the portal is what the page is for, so it
        // stands above the description rather than folded beside it.
        isReference(item) ? el('p', {}, referenceLink(item, false)) : null,
        descriptionView(item) ? el('h3', { class: 'page-heading' }, t('page.details')) : null,
        descriptionView(item)),
      el('div', { class: 'page-side' },
        // Nobody orders a reference, so there is nobody to order it for.
        isReference(item) ? null : section(t('page.summary'), false, el('p', {}, whoLabel())),
        included.length || optional.length
          ? section(t('page.scope'), true,
            included.length ? el('p', {}, el('strong', {}, t('page.included'))) : null,
            included.length ? el('ul', {}, included.map((i) => el('li', {}, partButton(i)))) : null,
            optional.length ? el('p', {}, el('strong', {}, t('page.options'))) : null,
            // Listed, not offered: an option ordered from here would land in the
            // basket without the Marktleistung it belongs to. The basket offers each
            // one beside its Marktleistung, where taking it means taking it with that.
            optional.length ? el('ul', {}, optional.map((o) => el('li', {}, partButton(o)))) : null,
            el('p', { class: 'muted' }, t('page.form')))
          : null,
        isReference(item)
          ? section(t('ref.mark'), true, el('p', {}, t('ref.note')))
          : null,
        isReference(item) ? null : section(t('page.approval'), false, el('p', {}, approval)),
        isReference(item) ? null : section(t('page.more'), false,
          el('p', { class: 'muted' }, `${t('info.price')}: ${item.price ? item.price : t('price.none')}`),
          el('p', { class: 'muted' },
            `${t('info.repeatable')}: ${item.multipleAllowed ? t('info.yes') : t('info.no')}`),
          windowNote(item) ? el('p', { class: 'muted' }, windowNote(item)) : null))));
}

// stepper is the cascade's way back on a narrow screen (ADR-0417), where one
// column shows at a time: a back button and the path chosen so far. A wide screen
// hides it — every column is on screen there, and a back button would go
// somewhere already in view.
function stepper(name, headings, groups) {
  const cols = [t('col.category'), t('col.group'), t('col.offering'), t('col.service')];
  // The words the columns show, not the keys they select by: a heading's key is
  // its first language's wording and the reader may be reading another.
  const said = (list, key, all, none) => {
    if (key === null) return all;
    const found = list.find((x) => x.key === key);
    return (found && found.text) || key || none;
  };
  const path = [
    state.step > 0 ? said(headings, state.category, t('cat.all'), t('cat.none')) : null,
    state.step > 1 ? said(groups, state.group, t('group.all'), t('group.none')) : null,
    state.step > 2 && state.offering ? name(state.offering) : null,
  ].filter(Boolean);
  return el('div', { class: 'stepper' },
    state.step > 0
      ? el('button', {
        class: 'secondary step-back',
        onclick: () => { state.step = Math.max(0, state.step - 1); render(); },
      }, `\u2039 ${t('step.back')}`)
      : null,
    el('span', { class: 'step-path' },
      path.length ? el('span', { class: 'muted' }, `${path.join(' \u203a ')} \u203a `) : null,
      el('strong', {}, cols[state.step] || cols[0])));
}

// What a keystroke redraws, and the node it redraws into. Both are reset by every
// render; a repaint before the first render, or after the view moved elsewhere, is
// a no-op rather than a write into a node nobody is looking at.
let catalogueBodyNode = null;
let catalogueBody = () => [];

function repaintCatalogueBody() {
  if (!catalogueBodyNode || !catalogueBodyNode.isConnected) return;
  paint(catalogueBodyNode, catalogueBody());
}

// pickShape takes or gives back one shape of one product.
//
// Where the catalogue says the product may be held more than once, a second tick
// is a second position rather than a change of mind — which is the case an answer
// per product could not hold. Where it may not, the tick moves: two positions of
// something nobody may hold twice is an order that cannot be satisfied, and the
// server refuses it, so offering it here would be offering a mistake.
function pickShape(id, variant, multiple) {
  const chosen = state.variants[id] || [];
  const at = chosen.indexOf(variant);
  if (at >= 0) {
    chosen.splice(at, 1);
  } else if (multiple) {
    chosen.push(variant);
  } else {
    chosen.length = 0;
    chosen.push(variant);
  }
  state.variants[id] = chosen;
  render();
}

// variantsMissing lists the basket's lines that still have no shape chosen.
//
// It walks the same expansion the basket draws, because the product carrying the
// variants is frequently an integral part nobody clicked: ordering a bundle is
// ordering the phone inside it, and the colour is still the orderer's to name.
//
// Held on the page as well as at the server. The server refuses such an order —
// it must, since the basket is one caller of a route anybody may call — but a
// round trip that comes back 400 loses the reader's place to tell them something
// they could be told without leaving it.
function variantsMissing() {
  const rel = state.release || {};
  const by = itemsById(rel);
  const seen = new Set();
  const out = [];
  const walk = (id) => {
    if (seen.has(id)) return;
    seen.add(id);
    if (((by[id] || {}).variants || []).length && !(state.variants[id] || []).length) {
      out.push(id);
    }
    for (const p of (rel.includes || {})[id] || []) walk(p);
  };
  for (const id of state.basket) walk(id);
  return out;
}

// renderBasket is the second step of the same screen: what has been chosen,
// before anybody is asked to approve it.
function renderBasket() {
  if (!state.basket.size) {
    return el('div', { class: 'empty' }, el('p', {}, t('basket.empty')));
  }
  const rel = state.release || {};
  const by = itemsById(rel);
  // Every chosen item and everything each one always carries, so the basket
  // shows what will actually be provisioned rather than what was clicked.
  const shown = [];
  const seen = new Set();
  const add = (id, integral) => {
    if (seen.has(id)) return;
    seen.add(id);
    shown.push({ id, integral });
    for (const p of (rel.includes || {})[id] || []) add(p, true);
  };
  for (const id of state.basket) add(id, false);

  // And what those products offer beside themselves, that nobody has taken.
  //
  // An aggregation is an offer, not a consequence, so it is never pulled in — it
  // is listed unticked and taken deliberately (ADR-0312).
  // It is listed *here* and not only in the column it hangs under because the
  // basket is the screen where somebody decides what they are actually asking
  // for: an offer reachable only by navigating back to a column they have left is
  // an offer they will not see. Taking one moves it into its level column, where
  // it is a position like any other.
  const offers = [];
  const offered = new Set();
  for (const x of shown) {
    for (const id of (rel.options || {})[x.id] || []) {
      if (offered.has(id) || seen.has(id) || !by[id]) continue;
      offered.add(id);
      offers.push(id);
    }
  }

  // The columns are the three levels, read from the one rule that decides them.
  //
  // They were "what was chosen" and "what came with it" — which is a different
  // question wearing the level names: whether a position can be taken out is
  // answered per row by its control, and where it sits is answered here. Reading
  // one off the other is what made the direct part of a bundle a Marktleistung in
  // the cascade and a Service here.
  const row = (x) => cell({
    text: textOf((by[x.id] || {}).texts, x.id),
    lead: x.integral
      ? el('button', {
        class: 'sq', disabled: 'disabled', title: t('note.included'),
        'aria-label': t('note.included'), 'data-icon': 'cart-off',
      }, svgIcon('cart-off'))
      : el('button', {
        class: 'sq',
        'aria-label': t('act.remove'),
        onclick: () => { state.basket.delete(x.id); render(); },
      }, 'X'),
    trail: infoButton(x.id),
  });
  const offerCell = (id) => cell({
    text: textOf((by[id] || {}).texts, id),
    // The same control the cascade uses, so a tick means one thing on the
    // whole page: it adds to the basket, and a second press takes it out.
    lead: toggle(rel, id, false),
    meta: [
      (by[id] || {}).price ? el('span', {}, by[id].price) : null,
      // The level it will sit under once it is taken, so the same position is
      // called the same thing before and after the decision.
      el('span', {}, levelName(rel, id)),
    ],
    trail: infoButton(id),
  });

  // One group per offering, and each group one line of the grid.
  //
  // The columns were three flat lists, each stacked on its own, so a row's height
  // in one had nothing to do with its height in the next: a service sat beside
  // whichever offering happened to share its line, and with two offerings in the
  // basket nothing said which service belonged to which. What the reader needs is
  // the relation, and the relation is the one thing three independent lists
  // cannot draw.
  //
  // So every offering is a line and its four cells are the grid's four columns in
  // that line. The grid makes a line as tall as its tallest cell, which is what
  // keeps the next offering from starting beside the last one's third service.
  //
  // Which offering a row belongs to is read off the same containment the level
  // is — ownerAmong walks up through what includes and offers it — and the level
  // itself is still levelOf's answer, not this grouping's.
  const roots = shown.filter((x) => levelOf(rel, x.id) === 'offering');
  const ownerOf = ownerAmong(rel, new Set(roots.map((x) => x.id)));
  const groups = roots.map((x) => ({ root: x, services: [], offers: [] }));
  const byRoot = new Map(groups.map((g) => [g.root.id, g]));
  // A service whose offering is not in the basket — an option taken from the
  // search while the product that offers it was not. It still gets a line of its
  // own rather than vanishing, because a position nobody can see is a position
  // nobody can take out.
  const loose = { root: null, services: [], offers: [] };
  for (const x of shown) {
    if (levelOf(rel, x.id) !== 'service') continue;
    (byRoot.get(ownerOf(x.id)) || loose).services.push(x);
  }
  for (const id of offers) (byRoot.get(ownerOf(id)) || loose).offers.push(id);
  if (loose.services.length || loose.offers.length) groups.push(loose);

  const cols = el('div', { class: 'cascade basket-groups' },
    // Named once, at the top: the three names belong to the grid, and repeating
    // them per group would make a table of tables. The third column is the gap
    // the cascade has there, so a basket and the catalogue above it keep the same
    // columns in the same places.
    el('div', { class: 'colhead' }, t('col.offering')),
    el('div', { class: 'colhead' }, t('col.service')),
    el('div', {}),
    el('div', { class: 'colhead' }, t('col.options')),
    // The labels on the second and fourth cells are for a narrow screen, where the
    // four cells of a line stack under each other and the names at the top no
    // longer stand above them (ADR-0417). A wide screen does not draw them.
    groups.flatMap((g) => [
      el('div', { class: 'col grp grp-first' }, g.root ? row(g.root) : null),
      el('div', { class: 'col grp', 'data-label': t('col.service') }, g.services.map(row)),
      el('div', { class: 'col grp' }),
      el('div', { class: 'col grp', 'data-label': t('col.options') }, g.offers.map(offerCell)),
    ]));

  // The forms below the basket rather than beside each row: a form is taller than a
  // row and an integral part asks its own questions, so a column that had to hold
  // both would put the cascade and a text field in the same width.
  const asking = shown.filter((x) => configFormOf(rel, x.id));

  // And which shape of each line was ordered, where the product comes in more than
  // one. Below the columns for the same reason, and above the forms because it is
  // the question that decides what the thing *is* rather than how it is set up.
  //
  // Nothing is selected when the list is drawn: variants are unordered on purpose,
  // so there is no first one to fall back on, and a colour chosen by the page is a
  // colour nobody chose.
  const choosing = shown.filter((x) => ((by[x.id] || {}).variants || []).length);

  return el('div', {},
    cols,
    choosing.length
      ? el('div', { style: 'margin-top:18px' }, choosing.map((x) => {
        const item = by[x.id] || {};
        const taken = state.variants[x.id] || [];
        // How many may be ticked is the catalogue's statement and not this
        // screen's: multipleAllowed already says whether somebody may hold the
        // product more than once, and a second rule here would be a second answer
        // to one question.
        const multiple = !!item.multipleAllowed;
        return el('div', { class: 'card cfg' },
          el('h3', {}, `${t('variant.label')}: ${textOf(item.texts, x.id)}`),
          el('p', { class: 'note' }, t(multiple ? 'variant.many' : 'variant.one')),
          el('div', {}, (item.variants || []).map((v) => el('label',
            { style: 'display:inline-block;margin-right:14px' },
            el('input', {
              type: multiple ? 'checkbox' : 'radio',
              name: `variant-${x.id}`,
              ...(taken.includes(v.id) ? { checked: 'checked' } : {}),
              onchange: () => pickShape(x.id, v.id, multiple),
            }),
            ' ', textOf(v.texts, v.id)))));
      }))
      : null,
    asking.length
      ? el('div', { style: 'margin-top:18px' }, asking.map((x) => el('div', { class: 'card cfg' },
        el('h3', {}, `${t('cfg.title')}: ${textOf((by[x.id] || {}).texts, x.id)}`),
        state.configError === x.id
          ? el('p', { class: 'error' }, t(state.configTaken ? 'cfg.taken' : 'cfg.invalid')) : null,
        el('div', {
          'data-configkey': x.id,
          'data-formid': configFormOf(rel, x.id),
          // What a directory field in the form searches through: this item in the
          // release it is offered from — with several catalogues laid over one another
          // (ADR-0522) that is not always the first.
          'data-release': (state.releaseOf || {})[x.id] || (rel && rel.id),
          'data-item': x.id,
        }, el('p', { class: 'note' }, t('cfg.loading'))))))
      : null,
    // What the "i" on a basket row opens. The button was drawn here from the
    // start and the panel was not, so pressing it set state.info, redrew the
    // page and showed nothing — a control that answers with a blank.
    //
    // It matters most on this screen. The basket is where somebody decides
    // whether to actually order the thing, and the panel is where the price, the
    // approval rule, the description and the picture are; a row here is a name
    // and two buttons, and the name is all they had to go on.
    //
    // Below the forms rather than above them, because it belongs to a row and the
    // forms belong to the order: a panel wedged between a row and the questions
    // that row asks would read as part of the question. render() harvests every
    // mounted form before it repaints, so opening this does not cost somebody
    // what they have typed.
    state.info && by[state.info]
      ? infoDialog(rel, by[state.info]) : null);
}

// --- What a product needs that its name does not say -------------------------
//
// A laptop is not fully described by being a laptop: somebody has to say which
// cost centre it is booked to. A product names an Atlas form, and the basket is
// where it is filled in — the last screen before an order exists, and the one that
// already shows what will actually be provisioned
// (ADR-0358).
//
// The form is rendered by Atlas's own form runtime, the one the Tasks app and the
// incident repair already use. Nothing here interprets a field: which questions
// there are, which are required and what counts as valid are the form's own
// statements, and a second copy of those rules would be wrong the first time
// somebody edits the form.

// amendKey is the bucket a correction's answers live in. It is deliberately not
// the item id: the same product can be in the basket and in an order at once, and
// one set of answers for both would put what somebody is correcting into what they
// are about to buy.
function amendKey(orderID, itemID) { return `amend:${orderID}:${itemID}`; }

// mounted holds the live form instances by mount key. A render replaces their
// containers, so each one is read back, destroyed and built again.
const mounted = new Map();
// schemas caches a form definition per id, so redrawing the basket does not refetch
// what has not changed.
const schemas = new Map();
// availability holds the live name checks of the mounted forms, by the same key.
const availability = new Map();

// availabilitySay words one name field's state (formviewer.js, ADR-0519).
function availabilitySay(status, { label, value, message }) {
  const fill = (key) => t(key).replace('{label}', label).replace('{value}', value).replace('{message}', message);
  switch (status) {
    case 'checking': return fill('avail.checking');
    case 'free': return fill('avail.free');
    case 'taken': return fill('avail.taken');
    case 'invalid': return fill('avail.invalid');
    default: return fill('avail.unknown');
  }
}

// harvest reads what is currently typed into every mounted form back into state.
// Called before the page is redrawn, because a form does not survive its container
// being replaced and whatever was typed would go with it.
function harvest() {
  for (const [itemID, form] of mounted) {
    try {
      const { data } = form.submit();
      state.config[itemID] = { ...(data || {}) };
    } catch { /* a form that cannot be read keeps the last values we had */ }
  }
}

// configFormOf names the form a product asks for, or '' for one that asks nothing.
function configFormOf(rel, id) {
  const it = itemsById(rel)[id];
  return (it && it.configForm) || '';
}

// answersFor is what will be sent: only the products actually in the basket, and
// only those that ask something. The server refuses anything else, and it is right
// to — but a page that sent it anyway would turn a stale basket into a refused
// order the person cannot explain.
function answersFor(rel, shown) {
  const out = {};
  for (const x of shown) {
    if (!configFormOf(rel, x.id)) continue;
    const given = state.config[x.id];
    if (given && Object.keys(given).length) out[x.id] = asText(given);
  }
  return out;
}

// fromText is the way back, for a form opened on answers an order already holds —
// a correction starts from what was answered, and the order kept it as text. A
// field that holds something else is handed its own kind again: a number field
// the number, a checkbox true for "true" and false otherwise, a multiple choice the
// list asText joined — handed the joined text, it opened with nothing chosen, and
// saving the correction dropped the earlier choice. What the person typed in this
// page is already of its kind and passes as it is.
function fromText(schema, answers) {
  const kinds = {};
  const walk = (components) => {
    for (const c of components || []) {
      if (c.key) kinds[c.key] = c.type;
      walk(c.components);
    }
  };
  walk(schema && schema.components);
  const out = { ...answers };
  for (const [key, value] of Object.entries(answers)) {
    if (typeof value !== 'string') continue;
    switch (kinds[key]) {
      case 'number':
        out[key] = value.trim() === '' || Number.isNaN(Number(value)) ? null : Number(value);
        break;
      case 'checkbox':
        out[key] = value === 'true';
        break;
      case 'checklist':
      case 'taglist':
        out[key] = value === '' ? [] : value.split(',');
        break;
      default:
    }
  }
  return out;
}

// asText is a form's answers as an order carries them: text. The order takes each
// answer as a string (ADR-0358) and the process reads it as one, while the form
// hands back what its field holds — a number field a number, a checkbox a boolean,
// a multiple choice a list. Sent as they are, those three made the product
// impossible to order: the server refused the whole basket with 400 over a field
// the form editor offers like any other. A list is its values joined by a comma,
// which is what FEEL's split() takes apart again; an empty answer is the empty
// string the server would have made of it anyway.
function asText(answers) {
  const out = {};
  for (const [key, value] of Object.entries(answers)) {
    if (value == null) out[key] = '';
    else if (Array.isArray(value)) out[key] = value.map(String).join(',');
    else if (typeof value === 'object') out[key] = JSON.stringify(value);
    else out[key] = String(value);
  }
  return out;
}

// mountConfigForms builds every form the basket is showing. Asynchronous because
// the form runtime is a lazy import; the container says so meanwhile.
async function mountConfigForms() {
  const hosts = [...document.querySelectorAll('[data-configkey]')];
  for (const [, form] of mounted) {
    try { form.destroy(); } catch { /* already gone with its container */ }
  }
  mounted.clear();
  for (const [, watch] of availability) watch.destroy();
  availability.clear();
  if (!hosts.length) return;

  let Form, decisionOptions, attachAvailabilityChecks, remote;
  try {
    const mod = await import('./formviewer.js');
    mod.ensureFormStyles();
    ({ Form } = await mod.loadFormViewer());
    ({ decisionOptions, attachAvailabilityChecks } = mod);
    remote = await import('./remote-select.js');
  } catch {
    for (const host of hosts) paint(host, el('p', { class: 'note' }, t('cfg.failed')));
    return;
  }

  for (const host of hosts) {
    const itemID = host.dataset.configkey;
    const formID = host.dataset.formid;
    try {
      if (!schemas.has(formID)) {
        const def = await api(`/api/v1/forms/${encodeURIComponent(formID)}`);
        schemas.set(formID, def && def.schema);
      }
      const schema = schemas.get(formID);
      if (!schema) throw new Error('no schema');
      // A directory field searches through the context the server authorizes: the
      // release's item for an order form, the task for a task's (ADR-0473). A form
      // with no such context — an action's — gets no search, as before.
      let transport = null;
      if (host.dataset.task) transport = remote.taskTransport(host.dataset.task);
      else if (host.dataset.release && host.dataset.item) {
        transport = remote.orderFormTransport(host.dataset.release, host.dataset.item);
      }
      const opts = { container: host, atlasDecisions: decisionOptions({ formId: formID }) };
      if (transport) opts.atlasRemote = remote.remoteAdapter({ transport, data: state.config[itemID] || {} });
      const form = new Form(opts);
      // Handed back what was typed before the last redraw, which is what makes the
      // basket survivable: adding a second product must not empty the first's form.
      const parsed = typeof schema === 'string' ? JSON.parse(schema) : schema;
      await form.importSchema(parsed, fromText(parsed, state.config[itemID] || {}));
      mounted.set(itemID, form);
      // A name field says while it is typed whether the name is still free
      // (ADR-0519); one known to be taken stops the order below.
      availability.set(itemID, attachAvailabilityChecks({
        form, host, schema: parsed, formId: formID, say: availabilitySay,
      }));
    } catch {
      // A form id that no longer resolves is a stale binding in the catalogue, not
      // a broken basket. Say so and leave the order possible: refusing it here
      // would let one edited form stop every order for that product.
      paint(host, el('p', { class: 'note' }, t('cfg.failed')));
    }
  }
}

// deriveStatus mirrors the server's own rule rather than asking for it: an order
// carries its lines, and its standing is computed from them so the two cannot
// disagree. Doing it here keeps that property — a stored status could.

// FOLLOW_TIMEOUT_MS is how long the process link waits for the server before it
// says so. Long enough for a slow scoped search on a busy engine, short enough
// that nobody reads the note as a page about to arrive.
const FOLLOW_TIMEOUT_MS = 20000;

// followProcess opens the lifecycle instance of one position of an order — the
// process that provisioned it and that later takes its actions and its return.
//
// It used to open the order's fulfilment process (atlas-auftrag-erfuellung). That
// orchestration answers "how was this order worked", which is not what somebody
// asks from a service they hold: they ask what the instance carrying that service
// is doing, which is the lifecycle process the actions on this page are sent to.
// Asked for so (2026-11-24): the link on an order opens the lifecycle instance of
// the position the entry is about.
//
// The instance is the one the order recorded on the position (ADR-0416), chosen by
// lifecycleOf: the strand a per-position lifecycle delivers every operation to, else
// the newest instance of the position's own process. A position placed before the
// server kept that record has no key, and is found by the search alone.
//
// Looked up when the link is pressed rather than resolved for every row: finding
// an instance is a search, and a table of thirty orders would be thirty searches
// to draw a column most readers never use. The recorded key is still checked
// against the search, because a key alone cannot say whether the instance is still
// held here: retention deletes an instance long before its order, and following a
// key to nothing reaches a replay view with nothing to replay.
//
// Whatever it finds out is said beside the row it was pressed from. It used to be
// said in state.error, which is painted above the table: an order further down the
// page produced a message off-screen, and the button read as broken — which is how
// it was reported. The one case that works navigates away, and the two that cannot
// are the two that have to be visible.
//
// And narrowed by definition, not only filtered by name afterwards. A search that
// names no definition reads every instance on the server and every variable of
// each, and on an installation of any size that does not come back: the note said
// "Wird abgefragt …" and stayed, which is how it was reported. Named, the search
// reads that definition's own index. Every deployed version is asked, newest
// first, because a position provisioned before the last redeploy is carried by the
// version it started on.
//
// And bounded in time. A lookup that never answers is the one outcome that must not
// look like "still asking": the reader waits for a page that is not coming.
async function followProcess(order, line) {
  const ref = followRef(order, line);
  state.following.set(ref, t('proc.asking'));
  render();
  const said = (what) => { state.following.set(ref, what); render(); };
  const giveUp = new AbortController();
  const timer = setTimeout(() => giveUp.abort(), FOLLOW_TIMEOUT_MS);
  try {
    const { process, key } = lifecycleOf(line);
    if (!process) {
      said(t('proc.none.order'));
      return;
    }
    const defs = await api('/api/v1/processes', { signal: giveUp.signal });
    const versions = (defs || [])
      .filter((d) => d.processId === process)
      .sort((a, b) => b.version - a.version);
    const query = `orderId=${order.id}`;
    // The recorded instance where there is one; any instance of the position's
    // process for this order where the record predates it.
    const wanted = (i) => i.processId === process && (!key || String(i.key) === String(key));
    const hits = [];
    let hit = null;
    for (const d of versions) {
      const page = await api(`/api/v1/instances/search?process=${d.key}` +
        `&q=${encodeURIComponent(query)}`, { signal: giveUp.signal });
      const found = (page && page.items) || [];
      hits.push(...found);
      // Archived first, and separately. The search falls back to the exported event
      // log when this server's own index has nothing, and marks what it answers with:
      // the instance was hard-deleted by history retention (ADR-0115) and exists only
      // in the export. Following one reaches a replay view with nothing to replay,
      // which says "Could not load this instance's replay." — a dead end two screens
      // from the page that knew better.
      hit = found.find((i) => !i.archived && wanted(i));
      if (hit) break;
    }
    if (!hit) {
      // What is known, and not a cause that was guessed. An instance that was never
      // started has no instance to remove, and that is what somebody reads this
      // message about on the day they ordered. A page that names a cause it cannot
      // know sends whoever reads it to look in the wrong place.
      const archived = hits.some((i) => i.archived && wanted(i));
      said(t(archived ? 'proc.archived' : 'proc.none.order'));
      return;
    }
    window.location.href = `/index.html#/operations/i/${hit.key}`;
  } catch (e) {
    said(giveUp.signal.aborted ? t('proc.slow') : `${t('portal.failed')} ${e.message}`);
  } finally {
    clearTimeout(timer);
  }
}

// lifecycleOf is the process carrying a position's lifecycle and the instance of it
// the order recorded (ADR-0416), or key 0 where none was recorded.
//
// A position bound to one lifecycle process (ADR-0425) is carried by that process;
// one still on the two-process binding by its provisioning process. A per-position
// lifecycle (ADR-0428) is the strand its provisioning started, which every later
// operation is delivered to — the server's own Line.StrandOf, read the same way; a
// per-operation one starts an instance per action, and the newest is the one that
// says how the position stands now.
function lifecycleOf(line) {
  const process = line.lifecycleProcess || line.provisionProcess || '';
  const perPosition = !!line.lifecycleProcess && line.lifecycleForm === 'per-position';
  const all = line.instances || [];
  for (let i = all.length - 1; i >= 0; i--) {
    const x = all[i];
    if (x.processId !== process) continue;
    if (perPosition && x.operation !== 'provision') continue;
    return { process, key: x.key };
  }
  return { process, key: 0 };
}

// followedLine is the position of an order whose lifecycle the order's link opens,
// under the entry it is drawn in: the Marktleistung the entry is about where the
// order carries it, else the first of its positions there that has a process at
// all. An order filed under two entries opens a different position under each,
// which is what each entry is about.
function followedLine(o, e) {
  const lines = e.refs.filter((r) => r.order === o).map((r) => r.line)
    .filter((l) => lifecycleOf(l).process);
  return lines.find((l) => l.itemId === e.id) || lines[0] || null;
}

// followRef is the row a lookup's answer belongs to.
function followRef(order, line) { return `${order.id}|${lineKey(line)}`; }

// followNote is what the link last found for this position, or nothing where it was
// never pressed. It sits under the button, which is what makes the press visible.
function followNote(order, line) {
  const said = line ? state.following.get(followRef(order, line)) : '';
  return said ? el('div', { class: 'muted follow-note' }, said) : null;
}

// lineKey is what one position is called, mirroring the server's own rule
// (ADR-0384): the
// product, and the shape of it where one was chosen.
//
// Written out here rather than read from the order, because a line placed before
// positions had names carries no key of its own and the rule reproduces it exactly.
// A page that approximated it would offer routes the server refuses, which is how
// a reader learns to distrust a screen.
function lineKey(line) {
  return line.variantId ? `${line.itemId}#${line.variantId}` : line.itemId;
}

// lineLabel is that position in words: the product as the catalogue names it, and
// the shape beside it where the product comes in more than one.
//
// Falls back to the ids, and for the reason the person column does: a product
// withdrawn from the catalogue, or an order against a release this reader's
// catalogue no longer carries, still has to say what was ordered.
function lineLabel(line) {
  const by = itemsById(state.release || {});
  const item = by[line.itemId];
  const name = item ? textOf(item.texts, line.itemId) : line.itemId;
  if (!line.variantId) return name;
  const shape = (item && (item.variants || []).find((v) => v.id === line.variantId));
  return `${name} — ${shape ? textOf(shape.texts, line.variantId) : line.variantId}`;
}

// --- What a position is called -------------------------------------------------
//
// Two Team Sites ordered twice are two positions with one product name, and the
// actions of both stood side by side under the same words: nobody could tell which
// site a button acts on. So a position somebody answered an order form for is named
// by that answer — the first one given, in the form's own order (asked for so,
// 2026-11-24). A name field, one the form checks for availability (ADR-0519), comes
// first, because that is the form itself saying which answer is a name.
//
// Read from the answers the line carries, as corrected since (ADR-0359); nothing on
// the server changes. The order is the form's and not the answers': those arrive as
// an object with sorted keys, which would name a site after its cost centre because
// "costCentre" sorts before "siteName". So the form definition is read — once per
// form, when an entry with answered positions is opened — and until it arrives a
// position is called by its product, as before, rather than by a name that changes
// a moment later. A form that no longer resolves falls back to the answers in key
// order: something somebody typed is still a better handle than none.

// NAMING_TYPES are the fields whose answer can name a position: what somebody typed
// or chose. A checkbox's "true" names nothing.
const NAMING_TYPES = new Set(['textfield', 'textarea', 'number', 'select', 'radio']);
// NAME_MAX bounds a name drawn beside a product, so a long text answer stays a handle.
const NAME_MAX = 60;
// namingAsked are the forms the naming asked for; namingFailed the ones that did not
// resolve.
const namingAsked = new Set();
const namingFailed = new Set();

// askPositionNames reads the forms the answered positions of one entry were ordered
// on, where the page does not hold them yet, and redraws once they are here.
function askPositionNames(refs) {
  const asks = [];
  for (const { line: l } of refs) {
    const id = l.configForm;
    if (!id || !l.config || schemas.has(id) || namingAsked.has(id)) continue;
    namingAsked.add(id);
    asks.push(api(`/api/v1/forms/${encodeURIComponent(id)}`)
      .then((def) => {
        if (def && def.schema) schemas.set(id, def.schema);
        else namingFailed.add(id);
      })
      // A form that cannot be read leaves the position named by its answers' keys.
      .catch(() => { namingFailed.add(id); }));
  }
  if (asks.length) Promise.all(asks).then(() => render());
}

// positionName is what names one position: the first answer given on its order
// form, or '' where it has none or its form is still being read.
function positionName(line) {
  const answers = line.config || {};
  const id = line.configForm;
  if (!id || !Object.keys(answers).length) return '';
  const said = (v) => (v == null ? '' : String(v).trim());
  const cut = (v) => (v.length > NAME_MAX ? `${v.slice(0, NAME_MAX - 1)}\u2026` : v);
  let schema = schemas.get(id);
  if (typeof schema === 'string') {
    try { schema = JSON.parse(schema); } catch { schema = null; }
  }
  if (!schema || !Array.isArray(schema.components)) {
    if (!namingFailed.has(id) && !schemas.has(id)) return '';
    for (const k of Object.keys(answers).sort()) {
      const v = said(answers[k]);
      if (v && v !== 'true' && v !== 'false') return cut(v);
    }
    return '';
  }
  const fields = [];
  const walk = (comps) => {
    for (const c of comps || []) {
      if (!c || typeof c !== 'object') continue;
      if (typeof c.key === 'string' && c.key && NAMING_TYPES.has(c.type)) fields.push(c);
      if (Array.isArray(c.components)) walk(c.components);
    }
  };
  walk(schema.components);
  const ordered = [...fields.filter((c) => c.atlasAvailability), ...fields.filter((c) => !c.atlasAvailability)];
  for (const c of ordered) {
    const v = said(answers[c.key]);
    if (!v) continue;
    // A choice is named by the words the form shows for it, not by its stored value.
    const option = (Array.isArray(c.values) ? c.values : []).find((o) => o && String(o.value) === v);
    return cut(option && option.label ? String(option.label) : v);
  }
  return '';
}

// positionLabel is a position in words with its name: the product, its shape, and
// what it was named on its order form.
function positionLabel(line) {
  const label = lineLabel(line);
  const name = positionName(line);
  // Replaced by functions: a name is what somebody typed, and a replacement string
  // would read its "$&" as a pattern.
  return name ? t('position.named').replace('{label}', () => label).replace('{name}', () => name) : label;
}

function deriveStatus(order) {
  const lines = order.lines || [];
  let provisioned = 0;
  let cancelled = 0;
  for (const l of lines) {
    const terminal = l.status === 'blocked'
      ? !!l.terminallyBlocked
      : ['done', 'skipped', 'rejected', 'abandoned', 'cancelled', 'returned'].includes(l.status);
    if (!terminal) return 'order.running';
    if (l.status === 'done' || l.status === 'skipped') provisioned++;
    if (l.status === 'cancelled') cancelled++;
  }
  if (!lines.length || provisioned === lines.length) return 'order.completed';
  // Withdrawn in full is its own answer. "Not fulfilled" is what an order says
  // when it tried and did not manage, and telling somebody that about their own
  // cancellation invites them to ask why it failed.
  if (cancelled === lines.length) return 'order.cancelled';
  return provisioned ? 'order.partial' : 'order.unfulfilled';
}

// cancellable mirrors the server's rule: what can still be taken back is what has
// not happened yet. Shown rather than hidden when nothing can be — an order that
// offers no way to withdraw it, with no word about why, is the case that produces
// the telephone call this whole thing exists to prevent.
function cancellable(order) {
  return (order.lines || []).some((l) => l.status === 'pending' || l.status === 'blocked');
}

// returnable mirrors the server's rule as far as the page can see it: a line is
// held, and nothing still held requires it. The second half is why this reads the
// order's own requires rather than only the line — giving back an account under a
// laptop that still uses it is the mistake the guard exists for, and offering the
// button would invite it before the server refused it.
function returnable(order, line) {
  if (line.status !== 'done' && line.status !== 'returnFailed') return false;
  // The return is an action like any other (ADR-0429): a product whose return only
  // an operator gives is not offered to the person who holds it.
  const ret = (line.actions || []).find((a) => a.effect === 'deprovision');
  if (ret && !(ret.triggers || []).includes('customer') && !state.mayFollowProcess) return false;
  // Held is wider than "done": a revocation only asked for has not happened, and
  // one that failed plainly has not. Either way the access is still there, and
  // offering to revoke what is underneath would invite the mistake the server
  // then refuses.
  const held = new Set((order.lines || [])
    .filter((l) => ['done', 'returning', 'returnFailed'].includes(l.status))
    .map((l) => l.itemId));
  const requires = order.requires || {};
  for (const [dependent, needs] of Object.entries(requires)) {
    if (held.has(dependent) && (needs || []).includes(line.itemId)) return false;
  }
  return true;
}

// grantingLines maps each product to the order line that granted it to the viewer:
// the newest line that is still held and whose order names the viewer as its
// recipient. Both conditions are the point. The orders on this page include ones
// placed for somebody else, and an older line for the same product — cancelled,
// refused, or held by a colleague — must not stand in for the viewer's own; keyed
// by product alone, the last order read won, and that is the oldest one.
function grantingLines(orders, meID) {
  const out = new Map();
  for (const o of orders || []) {
    if (meID && o.recipient && o.recipient !== meID) continue;
    for (const l of o.lines || []) {
      if (out.has(l.itemId)) continue;
      if (!['done', 'returning', 'returnFailed'].includes(l.status)) continue;
      out.set(l.itemId, { order: o, line: l });
    }
  }
  return out;
}

// giveBack starts a line's deprovisioning, then reloads. It asks first: revoking
// an access somebody has been using is the one thing on this page with a
// consequence outside Atlas, and a mis-click deletes an account.
async function giveBack(order, line) {
  if (state.busy) return;
  if (!window.confirm(t('portal.return.sure'))) return;
  state.busy = true;
  state.error = '';
  render();
  try {
    await api(`/api/v1/orders/${encodeURIComponent(order.id)}/lines/${encodeURIComponent(lineKey(line))}/return`,
      { method: 'POST' });
    state.busy = false;
    await load();
  } catch (e) {
    state.busy = false;
    state.error = `${t('portal.failed')} ${e.message}`;
    render();
  }
}

// cancel withdraws an order, then reloads: what the server did to each line is
// what the page then shows, rather than what the page assumed it would do.
async function cancel(order) {
  if (state.busy) return;
  state.busy = true;
  state.error = '';
  render();
  try {
    await api(`/api/v1/orders/${encodeURIComponent(order.id)}/cancel`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({}),
    });
    state.busy = false;
    await load();
  } catch (e) {
    state.busy = false;
    state.error = `${t('portal.failed')} ${e.message}`;
    render();
  }
}

// personName is who a principal id belongs to, or the id where nothing knows.
//
// The fallback is the point. A deleted account, a directory that would not load, a
// recipient from before this tenancy — the row still has to say who, and the id is
// the honest answer to "the name is no longer known". An empty cell would read as
// the column being broken.
function personName(id) {
  if (!id) return '';
  return state.directory.get(id) || id;
}

// orderNote is one order behind an entry of "my services": its number, when it
// was placed, how it stands as a whole, for whom where that is not the reader, and
// what can be done to it as a whole — withdraw what has not happened yet, and, for
// whoever may, follow the lifecycle instance of the position the entry e is about.
function orderNote(o, e) {
  const followed = followedLine(o, e);
  return el('div', { class: 'svc-order-head' },
    el('strong', {}, o.id),
    el('span', { class: 'muted' },
      ` \u00b7 ${new Date(o.createdAt / 1e6).toLocaleDateString(locale)} \u00b7 ${t(deriveStatus(o))}`),
    o.recipient && o.recipient !== state.meID
      ? el('span', { class: 'muted' }, ` \u00b7 ${t('tbl.person')}: ${personName(o.recipient)}`) : null,
    // An order in front of somebody because they hold one of its tasks, not
    // because it is theirs. Said, so nobody mistakes it for one they placed.
    o.held ? el('span', { class: 'muted' }, ` \u00b7 ${t('task.held')}`) : null,
    !o.held && cancellable(o)
      ? el('button', {
        class: 'linkish', disabled: state.busy, onclick: () => cancel(o),
      }, t('portal.cancel'))
      : null,
    state.mayFollowProcess && followed
      ? el('button', {
        class: 'linkish', title: t('proc.open'), disabled: state.busy, onclick: () => followProcess(o, followed),
      }, t('proc.open'))
      : null,
    followNote(o, followed));
}

// lineItem is one position of an order, as "my services" lists it under the
// Marktleistung it belongs to: its light, its name and status, why it waits or
// was refused, and what can be done to it — withdraw it, correct its details —
// with the open tasks of the processes working it beneath. The actions a held
// position offers, its return among them, are not here but in the entry's own row
// of actions (entryActions), where they are found without reading every position
// and without opening the older orders they came with.
function lineItem(o, l) {
  return el('li', {},
    el('span', { class: `dot ${l.status}` }),
    ' ', positionLabel(l), ' \u2014 ', t(`status.${l.status}`),
    // "Already held" was true when the order was placed; said as it stands now
    // where the reader has given the part back since.
    l.status === 'skipped' && entryWho(o) === 'me' && !state.held.has(l.itemId)
      ? el('span', { class: 'muted' }, ` (${t('services.part.goneSince')})`) : null,
    l.blockedBy && l.blockedBy.length
      ? el('span', { class: 'muted' }, ` (${t('portal.blockedBy')}: ${l.blockedBy.join(', ')})`) : null,
    l.reason ? el('span', { class: 'muted' }, ` (${t('portal.reason')}: ${l.reason})`) : null,
    amendedNote(l),
    !o.held && withdrawable(l)
      ? el('button', {
        class: 'linkish', disabled: state.busy, onclick: () => withdrawLine(o, l),
      }, state.busy ? t('line.withdrawing') : t('line.withdraw'))
      : null,
    !o.held && correctable(l)
      ? el('button', {
        class: 'linkish',
        disabled: state.busy,
        onclick: () => {
          harvest();
          state.editing = state.editing === `${o.id}|${lineKey(l)}` ? '' : `${o.id}|${lineKey(l)}`;
          state.configError = '';
          render();
        },
      }, t('line.details'))
      : null,
    detailsPanel(o, l),
    taskList(o, l));
}

// --- Actions on a held position (ADR-0429) ------------------------------------
//
// A product says what can be asked of what somebody holds — a larger mailbox, a
// password reset. The page draws a button per action the server says this person
// may ask for, labelled in the reader's language, and greys out the ones the
// position does not take right now with the reason as its title: whether it does is
// the process's business, read from where the process stands, so the page never
// holds a second copy of that rule. An action with a form opens it under the
// position, the way correcting the details does; one without asks first, because
// what it does reaches a system outside Atlas.

// actionLabel is what an action's button says. A product that still carries the
// operation map has a change and no label for it, and its key is not a word for a
// reader, so that one change is named by the page's own string.
function actionLabel(a) {
  return textOf(a.labels, a.key === 'change' ? t('action.change') : a.key);
}

// actingKey is the bucket an action form's answers live in.
function actingKey(orderID, line, action) { return `act:${orderID}:${line}:${action}`; }

// newCommandId names one request to the process, so a retry is the same request.
function newCommandId() {
  if (window.crypto && typeof window.crypto.randomUUID === 'function') return window.crypto.randomUUID();
  return `cmd-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

// askLineActions asks, for the held positions of one entry of "my services",
// which actions they offer — when that entry is opened, and not for every position
// of every order on each load. Asking for all of them cost one request per held
// position with a lifecycle process on every load, before anything could be drawn,
// for buttons nobody sees until they open the entry. Only a held position of a
// product with a lifecycle process is asked: anything else has none.
//
// Each position is asked once per load (state.actionsAsked, cleared by load). What
// an earlier load found stays drawn until the new answer arrives, so the buttons
// do not blink out while a refresh asks again.
//
// A position given back (or being given back) is asked too: its actions stay in
// view, greyed out (lineGone), so the reader sees what the product offered and that
// it offers nothing more — rather than buttons the server then refuses with a 409,
// which is what a cached answer from while it was held used to draw.
function askLineActions(refs) {
  const asks = [];
  for (const { order: o, line: l } of refs) {
    if (o.held || !(l.status === 'done' || lineGone(l)) || !l.lifecycleProcess) continue;
    const ref = `${o.id}|${lineKey(l)}`;
    if (state.actionsAsked.has(ref)) continue;
    state.actionsAsked.add(ref);
    asks.push(api(`/api/v1/orders/${encodeURIComponent(o.id)}/lines/${encodeURIComponent(lineKey(l))}/actions`)
      .then((r) => {
        if (r && r.actions && r.actions.length) state.lineActions.set(ref, r.actions);
        else state.lineActions.delete(ref);
      })
      // A position whose actions cannot be read shows none; the rest of the page
      // is still the person's services.
      .catch(() => {}));
  }
  if (asks.length) Promise.all(asks).then(() => render());
}

// lineGone is a position that was held and is given back, or on its way back: no
// action can be asked of it any more (the server answers 409, heldRefusal), whatever
// an answer read while it was still held said.
function lineGone(line) {
  return line.status === 'returning' || line.status === 'returned' || line.status === 'returnFailed';
}

function actionButtons(order, line) {
  const list = state.lineActions.get(`${order.id}|${lineKey(line)}`) || [];
  // The position's own status decides first: the cached answer may be from a load
  // before the return, when every button was still available.
  const gone = line.status !== 'done';
  return list.map((a) => el('button', {
    class: 'linkish',
    'data-action': a.key,
    disabled: state.busy || gone || !a.available,
    title: gone ? `${t(`status.${line.status}`)} \u2013 ${t('action.gone')}` : (a.available ? '' : (a.why || '')),
    onclick: () => openAction(order, line, a),
  }, actionLabel(a)));
}

function openAction(order, line, action) {
  if (line.status !== 'done') return;
  if (action.form) {
    harvest();
    const k = actingKey(order.id, lineKey(line), action.key);
    state.acting = state.acting === k ? '' : k;
    state.actingCommand = newCommandId();
    state.configError = '';
    render();
    return;
  }
  if (!window.confirm(`${t('action.sure')} ${actionLabel(action)}`)) return;
  askAction(order, line, action, newCommandId(), {});
}

// actionPanel is the open action's form, under the position it belongs to.
function actionPanel(order, line) {
  // A form opened while the position was held closes once it is given back: what
  // it would send can no longer be asked.
  if (line.status !== 'done') return null;
  const list = state.lineActions.get(`${order.id}|${lineKey(line)}`) || [];
  const action = list.find((a) => a.form && state.acting === actingKey(order.id, lineKey(line), a.key));
  if (!action) return null;
  const key = state.acting;
  return el('div', { class: 'card cfg', style: 'margin-top:8px' },
    el('p', {}, el('strong', {}, actionLabel(action))),
    state.configError === key ? el('p', { class: 'error' }, t('cfg.invalid')) : null,
    el('div', { 'data-configkey': key, 'data-formid': action.form },
      el('p', { class: 'note' }, t('cfg.loading'))),
    el('div', { class: 'row', style: 'margin-top:10px' },
      el('button', {
        class: 'primary', disabled: state.busy,
        onclick: () => sendActionForm(order, line, action),
      }, state.busy ? t('action.sending') : t('action.send')),
      el('button', {
        disabled: state.busy,
        onclick: () => {
          harvest();
          delete state.config[key];
          state.acting = '';
          state.configError = '';
          render();
        },
      }, t('line.close'))));
}

function sendActionForm(order, line, action) {
  const key = state.acting;
  const form = mounted.get(key);
  if (form) {
    const { errors } = form.submit();
    if (errors && Object.keys(errors).length) {
      state.configError = key;
      render();
      return;
    }
  }
  harvest();
  askAction(order, line, action, state.actingCommand, state.config[key] || {});
}

async function askAction(order, line, action, commandId, variables) {
  if (state.busy) return;
  state.busy = true;
  state.error = '';
  state.configError = '';
  render();
  try {
    await api(`/api/v1/orders/${encodeURIComponent(order.id)}/lines/${encodeURIComponent(lineKey(line))}` +
      `/actions/${encodeURIComponent(action.key)}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ commandId, variables }),
    });
    delete state.config[actingKey(order.id, lineKey(line), action.key)];
    state.acting = '';
    state.actionSent = { ref: `${order.id}|${lineKey(line)}`, label: actionLabel(action) };
    await load();
  } catch (e) {
    state.error = `${t('portal.failed')} ${e.message}`;
  } finally {
    state.busy = false;
    render();
  }
}

// actionSentNote says the last action was asked for. The position's status does not
// change — it is held before and after — so without this a pressed button would
// look like it did nothing.
function actionSentNote(order, line) {
  const sent = state.actionSent;
  if (!sent || sent.ref !== `${order.id}|${lineKey(line)}`) return null;
  return el('span', { class: 'muted' }, ` (${t('action.sent')} ${sent.label})`);
}

// --- The open tasks of a position (ADR-0416) --------------------------------
//
// "Wartet" says a position is not done; it does not say on whom. Under each
// position stands every open task of the processes working it, whom it waits for,
// and — for whoever holds it — the task's own form, answered here rather than in a
// second window.
//
// The server decides all three: which tasks there are (from the instances the
// order records on the position, never from a search), whom they wait for (by the
// approval rule where the task is an approval, which is how an orderer knows it),
// and whether this reader may answer (the task route's own gate). The page draws.

// fetchTasks reads the tasks, and the orders the reader holds a task in, without
// touching the order list, so it can run beside the read of the orders; mergeTasks
// lists those orders beside the reader's own once both are in. A failure leaves the
// orders as they were: a missing task list is a list missing, not an order missing.
async function fetchTasks() {
  try {
    return await api('/api/v1/shop/tasks');
  } catch {
    return null; // no task list; the orders still stand
  }
}

function mergeTasks(got) {
  state.tasks = (got && got.tasks) || [];
  state.tasksTruncated = !!(got && got.truncated);
  const own = new Set(state.orders.map((o) => o.id));
  for (const o of (got && got.orders) || []) {
    if (!own.has(o.id)) state.orders.push({ ...o, held: true });
  }
  state.orders.sort((a, b) => (b.createdAt || 0) - (a.createdAt || 0));
}

// tasksOf are the open tasks of one position.
function tasksOf(order, line) {
  const key = lineKey(line);
  return (state.tasks || []).filter((x) => x.orderId === order.id && x.positionId === key);
}

// holderText is whom a task waits for, as the reader knows it.
function holderText(task) {
  const h = task.holder || {};
  const by = {
    fixed: 'task.by.fixed', role: 'task.by.role', superior: 'task.by.superior',
    person: 'task.waits.person', group: 'task.waits.group',
  }[h.kind];
  if (!by) return t('task.open');
  return h.name ? `${t(by)} ${h.name}` : t(by);
}

// taskFormKey is where a task's answers are kept between redraws, beside the
// basket's: the same mounting and the same harvesting serve both.
const taskFormKey = (task) => `task:${task.key}`;

function taskList(order, line) {
  const list = tasksOf(order, line);
  if (!list.length) return null;
  return el('ul', { class: 'tasks' }, list.map((task) => el('li', { 'data-task': String(task.key) },
    el('span', { class: 'task-name' }, task.name),
    ' \u00b7 ', el('span', { class: 'task-holder' }, holderText(task)),
    task.dueDate
      ? el('span', { class: 'muted' },
        ` \u00b7 ${t('task.due')} ${new Date(task.dueDate).toLocaleDateString(locale)}`)
      : null,
    task.mayWork
      ? el('button', {
        class: 'linkish', disabled: state.busy,
        onclick: () => toggleTask(task),
      }, state.taskOpen === String(task.key) ? t('line.close') : t('task.work'))
      : null,
    taskPanel(task))));
}

// toggleTask opens a task's form, seeded with what the task already holds, or
// closes it. Seeded because a form that opened empty would answer a question with
// nothing the process had already filled in.
async function toggleTask(task) {
  harvest();
  const key = taskFormKey(task);
  if (state.taskOpen === String(task.key)) {
    state.taskOpen = '';
    delete state.config[key];
    render();
    return;
  }
  state.taskOpen = String(task.key);
  state.taskError = '';
  if (task.formId && !state.config[key]) {
    try {
      const scope = task.elementInstanceKey || task.processInstanceKey;
      state.config[key] = (await api(`/api/v1/instances/${scope}/variables`)) || {};
    } catch {
      state.config[key] = {};
    }
    // And the order's people by name, for the form to say for whom. They are not
    // form fields, so answering never writes a name into the process: the order and
    // the process keep ids (ADR-0314), and a name is only for the reader.
    const order = state.orders.find((o) => o.id === task.orderId);
    if (order) {
      const vars = state.config[key];
      if (vars.recipientName == null) vars.recipientName = personName(order.recipient);
      if (vars.ordererName == null) vars.ordererName = personName(order.orderer);
    }
  }
  render();
}

function taskPanel(task) {
  if (state.taskOpen !== String(task.key)) return null;
  const key = taskFormKey(task);
  return el('div', { class: 'card cfg', style: 'margin-top:8px' },
    state.taskError ? el('p', { class: 'error' }, state.taskError) : null,
    task.formId
      ? el('div', { 'data-configkey': key, 'data-formid': task.formId, 'data-task': task.key },
        el('p', { class: 'note' }, t('cfg.loading')))
      : el('p', { class: 'note' }, t('task.noForm')),
    el('div', { class: 'row', style: 'margin-top:10px' },
      el('button', {
        class: 'primary', disabled: state.busy,
        onclick: () => completeTask(task),
      }, state.busy ? t('task.completing') : t('task.complete'))));
}

// completeTask answers a task with what its form holds. The form checks itself
// first, as the Tasks app's does: a required field left empty is the reader's to
// fill in, not the server's to refuse.
async function completeTask(task) {
  const key = taskFormKey(task);
  let data = {};
  const form = mounted.get(key);
  if (form) {
    let result;
    try { result = form.submit(); } catch { result = { data: {}, errors: {} }; }
    if (result.errors && Object.keys(result.errors).length) {
      state.taskError = t('cfg.invalid');
      render();
      return;
    }
    data = result.data || {};
  } else if (task.formId) {
    state.taskError = t('task.formFailed');
    render();
    return;
  }
  state.busy = true;
  state.taskError = '';
  render();
  try {
    await api(`/api/v1/tasks/${task.key}/complete`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ variables: data }),
    });
    state.taskOpen = '';
    delete state.config[key];
    mounted.delete(key);
    await load();
  } catch (e) {
    state.taskError = `${t('portal.failed')} ${e.message}`;
  } finally {
    state.busy = false;
    render();
  }
}

// --- Changing one position ---------------------------------------------------
//
// Two acts, and the page keeps them as far apart as the server does
// (ADR-0359). Withdrawing a
// position takes it back; correcting the details changes what was recorded about
// it and never what it is. Ordering something else is neither, and the page does
// not pretend otherwise: give it back and order the other thing.

// withdrawable mirrors the server's rule so the page does not offer what it will
// refuse. Two things: the status must be one that has not happened yet, and the
// position must not be one its whole always carries — the basket does not let
// anybody deselect such a part, and offering it here would be the same rule
// holding in one screen and not the other.
function withdrawable(line) {
  return !line.integral && (line.status === 'pending' || line.status === 'blocked');
}

// correctable mirrors the other half. A position that asks for no details has none
// to correct; one being provisioned now is refused until its process has finished;
// a closed one delivered nothing under these details.
function correctable(line) {
  if (!line.configForm) return false;
  return ['pending', 'blocked', 'done', 'returning', 'returnFailed'].includes(line.status);
}

async function withdrawLine(order, line) {
  state.busy = true;
  state.error = '';
  render();
  try {
    await api(`/api/v1/orders/${encodeURIComponent(order.id)}/lines/${encodeURIComponent(lineKey(line))}/cancel`,
      { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
    await load();
  } catch (e) {
    state.error = `${t('portal.failed')} ${e.message}`;
  } finally {
    state.busy = false;
    render();
  }
}

async function saveDetails(order, line) {
  const key = amendKey(order.id, lineKey(line));
  const form = mounted.get(key);
  if (form) {
    const { errors } = form.submit();
    if (errors && Object.keys(errors).length) {
      state.configError = key;
      render();
      return;
    }
  }
  harvest();
  state.busy = true;
  state.error = '';
  state.configError = '';
  render();
  try {
    await api(`/api/v1/orders/${encodeURIComponent(order.id)}/lines/${encodeURIComponent(lineKey(line))}/details`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ config: asText(state.config[key] || {}) }),
      });
    state.editing = '';
    delete state.config[key];
    await load();
  } catch (e) {
    state.error = `${t('portal.failed')} ${e.message}`;
  } finally {
    state.busy = false;
    render();
  }
}

// detailsPanel is the correction, open under the position it belongs to.
function detailsPanel(order, line) {
  const key = amendKey(order.id, lineKey(line));
  if (state.editing !== `${order.id}|${lineKey(line)}`) return null;
  // Seeded from what the order carries, so the form opens on what was answered
  // rather than empty — a correction is an edit, not a second filling-in.
  if (!state.config[key]) state.config[key] = { ...(line.config || {}) };
  return el('div', { class: 'card cfg', style: 'margin-top:8px' },
    state.configError === key ? el('p', { class: 'error' }, t('cfg.invalid')) : null,
    el('div', {
      'data-configkey': key, 'data-formid': line.configForm,
      'data-release': order.releaseId, 'data-item': line.itemId,
    }, el('p', { class: 'note' }, t('cfg.loading'))),
    el('div', { class: 'row', style: 'margin-top:10px' },
      el('button', {
        class: 'primary', disabled: state.busy,
        onclick: () => saveDetails(order, line),
      }, state.busy ? t('line.saving') : t('line.save')),
      el('button', {
        disabled: state.busy,
        onclick: () => {
          harvest();
          state.editing = '';
          state.configError = '';
          delete state.config[key];
          render();
        },
      }, t('line.close'))));
}

// amendedNote says a position's details were corrected after it was held, and what
// they said before. Kept on the page rather than only in the record: somebody
// reading their own order should not have to ask why the cost centre changed.
function amendedNote(line) {
  const list = line.amendments || [];
  if (!list.length) return null;
  const was = list.map((a) => Object.entries(a.was || {})
    .map(([k, v]) => `${k}: ${v}`).join(', ')).filter(Boolean);
  return el('span', { class: 'muted' },
    ` (${t('line.amended')}${was.length ? `, ${t('line.amendedFrom')} ${was.join(' / ')}` : ''})`);
}

// --- What somebody currently holds ------------------------------------------
//
// Read from the inventory, not assembled from the orders on this page: the order
// that granted a right is deleted by retention long before the right ends
// (ADR-0312), so a list built from orders would start losing services on the
// ninetieth day.
// depthOf is how far down the containment graph an item sits: 0 for something
// nothing contains, 1 for its parts, and so on. It is what puts a held service
// in the column it belongs to rather than all of them in one list.
//
// Shortest path wins, because a part can belong to more than one whole and the
// column it reads best in is the highest place it appears.
function depthOf(release, id) {
  const parentOf = parentMap(release);
  let d = 0;
  let at = id;
  const seen = new Set();
  while (parentOf.has(at) && !seen.has(at)) {
    seen.add(at);
    at = parentOf.get(at);
    d += 1;
    if (d > 8) break;
  }
  return d;
}

// ownerAmong returns a function naming, for any product, the offering among
// `roots` it hangs under — or '' when it hangs under none of them.
//
// Up through what includes it and what offers it, both, because a basket groups by
// belonging and an option belongs to its offering exactly as much as a part does.
// That is a different question from the level, and depthOf is not asked it: an
// option is a service by depth whichever offering is in the basket, but which
// line it sits on depends on which one is.
//
// Breadth-first and every parent rather than the first one depthOf keeps. A part
// offered by two products — one case for two phones — belongs to whichever of
// them is in this basket, and the first parent in the release may be the one that
// is not. Ties go to the root nearest in the graph, then to the one the release
// lists first, so the same basket always draws the same lines.
function ownerAmong(release, roots) {
  // Every parent of every part, worked out once per release (memo).
  const parents = memo(release, 'allParents', () => {
    const all = new Map();
    const link = (whole, part) => {
      if (!all.has(part)) all.set(part, []);
      all.get(part).push(whole);
    };
    for (const [whole, parts] of Object.entries(release.includes || {})) parts.forEach((p) => link(whole, p));
    for (const [whole, parts] of Object.entries(release.options || {})) parts.forEach((p) => link(whole, p));
    return all;
  });
  return (id) => {
    const seen = new Set([id]);
    let level = [id];
    while (level.length) {
      const next = [];
      for (const at of level) {
        for (const up of parents.get(at) || []) {
          if (roots.has(up)) return up;
          if (!seen.has(up)) { seen.add(up); next.push(up); }
        }
      }
      level = next;
    }
    return '';
  };
}

// headingsHeld is the Kategorie or Produktgruppe column of what somebody holds,
// read off the same products the catalogue reads it off.
//
// **Off the root, not off the held item.** Both strings are attributes of the
// offering (ADR-0383): the cascade collects them from the products nothing
// contains, so a service two edges down has never had a heading of its own to
// carry. Read directly from what a person holds, this column showed "Ohne
// Kategorie" for every service they have while the catalogue showed real headings
// for the same things — the two sides of the shop disagreeing about one field,
// which is exactly what ADR-0360 promised they would not do.
//
// So each held id is resolved to the product it belongs to and the heading is read
// there, which is the same answer the person saw when they ordered it.
//
// Sorted and bucketed like the catalogue's own two columns, for the reasons given
// at categoriesOf: there is nothing on a string to sort by, and the bucket is last
// and only appears when something is in it.
function headingsHeld(rel, by, ids, field) {
  return headingsOf(ids.map((id) => by[rootOf(rel, id)] || {}), field);
}

// building is what this person has ordered for themselves and does not hold yet:
// per product, how many positions are on their way and the furthest state one of
// them has reached, so "my services" can show a thing still being set up beside
// the things already there. Read from the open lines of the orders on this page.
function building(orders, meID) {
  const rank = { blocked: 0, pending: 1, running: 2 };
  const out = new Map();
  for (const o of orders || []) {
    if (meID && o.recipient && o.recipient !== meID) continue;
    for (const l of o.lines || []) {
      if (!(l.status in rank)) continue;
      const was = out.get(l.itemId);
      out.set(l.itemId, {
        count: (was ? was.count : 0) + 1,
        status: was && rank[was.status] >= rank[l.status] ? was.status : l.status,
      });
    }
  }
  return out;
}

// progressOf is how far a Marktleistung this person holds or has ordered is
// provisioned: of the offering itself, every part it always brings, and every
// option they took, how many they hold. The rest are on their way. It is what the
// light and the pie of "my services" show.
function progressOf(rel, id, open) {
  const by = itemsById(rel);
  const item = by[id] || { id };
  const taken = (p) => state.held.has(p.id) || open.has(p.id);
  const parts = [id, ...offeringParts(rel, item, 'includes').map((p) => p.id),
    ...offeringParts(rel, item, 'options').filter(taken).map((p) => p.id)];
  const unique = [...new Set(parts)];
  const ready = unique.filter((p) => state.held.has(p)).length;
  // What is not held is either on its way (an open position) or not: given back,
  // withdrawn, refused, or never delivered. Only the first is "being set up"; a
  // Marktleistung whose missing parts nobody is providing is incomplete, and
  // saying "being set up" about it promises something no process is doing.
  const coming = unique.filter((p) => !state.held.has(p) && open.has(p));
  let status = 'done';
  if (ready < unique.length) {
    if (coming.some((p) => open.get(p).status === 'running')) status = 'running';
    else if (coming.length) status = 'pending';
    else status = 'incomplete';
  }
  return { ready, total: unique.length, status, coming: coming.length };
}

// serviceState is the light and the words beside a row of "my services", the same
// lights the order list draws per position: green where the Marktleistung and
// everything it brings is there, the order's running or waiting colour while a part
// of it is still being set up, and how many of it somebody holds.
function serviceState(rel, id, open, lineOf) {
  const n = state.heldCount.get(id) || (state.held.has(id) ? 1 : 0);
  const coming = open.get(id);
  const giving = lineOf.get(id);
  const prog = progressOf(rel, id, open);
  let status = prog.status;
  let label = status === 'done' ? t('services.ready') : progressText(prog);
  if (giving && giving.line.status === 'returning') { status = 'returning'; label = t('status.returning'); }
  const parts = [];
  if (n > 1 || (n && coming)) parts.push(fill(t('services.count'), n));
  if (coming) parts.push(fill(t('services.building'), coming.count));
  return {
    status, label, n, prog,
    lead: el('span', { class: `dot ${status}`, title: label, role: 'img', 'aria-label': label }),
    meta: parts.length ? parts.join(' \u00b7 ') : null,
  };
}

function progressText(prog) {
  const key = prog.status === 'incomplete' ? 'services.incomplete' : 'services.progress';
  return t(key).replace('{done}', String(prog.ready)).replace('{total}', String(prog.total));
}

// lackingOf is what a held Marktleistung carries and this person does not hold:
// an option never taken, or a part given back or withdrawn on its own, and not
// already ordered again. "My services" offers it, with the catalogue's control,
// because this is where somebody looks for what their bundle lacks — the
// catalogue lists a part only beneath its product, and offers no Marktleistung of
// its own for it (ADR-0312, amended 2026-10-28). These are offers, not services
// held: the list of what somebody has stays a list of Marktleistungen.
function lackingOf(rel, id) {
  const by = itemsById(rel);
  if (!state.held.has(id)) return [];
  return descendantsOf(rel, id).filter((d) => !state.held.has(d.id) && !orderedAlready(d.id) && by[d.id]);
}

// --- "My services": what somebody holds and what they ordered, in one place ----
//
// The shop used to answer two questions on two screens: "what do I have" and
// "what did I order". They are the same things seen at two moments, and a person
// looking for their laptop had to know whether it was still an order or already a
// service to know which screen to open. So there is one screen: an entry per
// Marktleistung and per person it is for, lit and drawn as a pie by how far it is
// provisioned, and opened to the orders and positions behind it, the tasks they
// wait on, and the actions — the intermediate events its lifecycle process takes —
// that can be asked of it.
//
// The entries for the reader come from the inventory first, as they did: the order
// that granted a right is deleted by retention long before the right ends
// (ADR-0312). The orders on the page add what is still on its way, what was
// refused or withdrawn, and the orders placed for other people or waiting on one of
// the reader's tasks, which have no inventory here to be read from.

// entryWho is whom an order is for, as "my services" files it: "me" for the reader,
// else the recipient's principal id.
function entryWho(o) {
  const who = o.recipient || o.orderer || '';
  return !who || who === state.meID ? 'me' : who;
}

// serviceEntries are the rows of "my services", one per person and Marktleistung,
// each with the order positions behind it, newest order first.
function serviceEntries(rel) {
  const entries = new Map();
  const entryFor = (who, id) => {
    const key = `${who}|${id}`;
    if (!entries.has(key)) entries.set(key, { key, who, mine: who === 'me', id, refs: [] });
    return entries.get(key);
  };
  // What the reader holds or has on its way, filed under the Marktleistung it came
  // with — ownerAmong, the basket's rule, so a case offered by two phones sits
  // under the phone this person has.
  const open = building(state.orders, state.meID);
  const ids = [...new Set([...state.held.keys(), ...open.keys()])];
  const offerings = ids.filter((id) => levelOf(rel, id) === 'offering');
  const ownerOf = ownerAmong(rel, new Set(offerings));
  for (const id of ids) {
    entryFor('me', levelOf(rel, id) === 'offering' ? id : (ownerOf(id) || rootOf(rel, id)));
  }
  // Every position of every order, under the Marktleistung of the same order it
  // belongs to. A product this catalogue no longer carries is its own entry: an
  // order for it still has to say what was ordered.
  const by = itemsById(rel);
  for (const o of state.orders || []) {
    const lines = o.lines || [];
    const roots = new Set(lines.map((l) => l.itemId)
      .filter((id) => !by[id] || levelOf(rel, id) === 'offering'));
    const owner = ownerAmong(rel, roots);
    const who = entryWho(o);
    for (const l of lines) {
      const id = roots.has(l.itemId) ? l.itemId : (owner(l.itemId) || rootOf(rel, l.itemId));
      entryFor(who, id).refs.push({ order: o, line: l });
    }
  }
  return [...entries.values()];
}

// ordersState is how an entry stands read off its positions alone — for somebody
// else's entry, which has no inventory on this page, and for one of the reader's
// that holds nothing any more. The newest position of each product counts.
function ordersState(e) {
  const newest = new Map();
  for (const r of e.refs) if (!newest.has(r.line.itemId)) newest.set(r.line.itemId, r.line);
  const lines = [...newest.values()];
  const ready = lines.filter((l) => l.status === 'done' || l.status === 'skipped').length;
  const prog = { ready, total: lines.length || 1 };
  let status = 'done';
  if (lines.some((l) => l.status === 'running')) status = 'running';
  else if (lines.some((l) => l.status === 'pending' || l.status === 'blocked')) status = 'pending';
  else if (lines.some((l) => l.status === 'returning')) status = 'returning';
  else if (ready < lines.length) {
    // The Marktleistung itself refused, withdrawn or given back says so; one that
    // is there with parts missing and nothing on its way is incomplete.
    const own = newest.get(e.id);
    status = own && own.status !== 'done' && own.status !== 'skipped' ? own.status : 'incomplete';
  }
  prog.status = status;
  const n = e.refs.filter((r) => r.line.itemId === e.id && (r.line.status === 'done' || r.line.status === 'returning')).length;
  let label = t('services.ready');
  if (status === 'running' || status === 'pending' || status === 'incomplete') label = progressText(prog);
  else if (status !== 'done') label = t(`status.${status}`);
  return { status, label, n, prog, meta: null };
}

// entryState is an entry's light, pie and words. The reader's own entries are read
// as before, off the inventory and the orders still on their way (serviceState);
// the rest off their positions.
function entryState(rel, e, open, lineOf) {
  const parts = [e.id, ...descendantsOf(rel, e.id).map((d) => d.id)];
  const current = e.mine && parts.some((p) => state.held.has(p) || open.has(p));
  const st = current ? serviceState(rel, e.id, open, lineOf) : ordersState(e);
  const tasks = e.refs.filter((r) => tasksOf(r.order, r.line).length).length;
  let phase = 'ended';
  if (st.status === 'done') phase = 'ready';
  else if (st.status === 'incomplete') phase = 'incomplete';
  else if (['running', 'pending', 'blocked', 'returning'].includes(st.status)) phase = 'building';
  return { ...st, tasks, phase };
}

// entryMatches is the filter above "my services": whose entries, the phase chosen,
// and the words typed — matched against the name, the person it is for, the
// order numbers behind it and the words of its status.
function entryMatches(rel, e, st) {
  const f = state.svc;
  if (f.who === 'me' && !e.mine) return false;
  if (f.who === 'others' && e.mine) return false;
  if (f.phase === 'task' ? !st.tasks : (f.phase && f.phase !== st.phase)) return false;
  const q = f.q.trim().toLowerCase();
  if (!q) return true;
  // A position is found by the name its order form gave it too, which needs the
  // form; read once per form, the first time somebody searches.
  askPositionNames(e.refs);
  const by = itemsById(rel);
  const hay = [
    textOf((by[e.id] || {}).texts, e.id), e.id, st.label,
    e.mine ? '' : `${personName(e.who)} ${e.who}`,
    ...e.refs.map((r) => `${r.order.id} ${lineLabel(r.line)} ${positionName(r.line)}`),
  ].join(' ').toLowerCase();
  return hay.includes(q);
}

// entryActions are the actions a held position of the entry offers — the
// intermediate events its lifecycle process listens for, a larger mailbox, a
// password reset — and its return, as buttons, each named after the part it acts on
// where that is not the Marktleistung itself, or where there is more than one, and
// after the name its order form gave it (positionName), so two Team Sites are told
// apart by their own names; with the open action's form beneath.
//
// Every position is a hold of its own (ADR-0570), so each
// can be given back on its own here, beside what else can be asked of it. Where two
// positions would read the same — two environments answered «Developer» on the
// first field of their form — the order they came with is added, because a button
// that does not say which one it acts on is a button nobody can press safely.
function entryActions(e) {
  askLineActions(e.refs);
  askPositionNames(e.refs);
  const held = e.refs.filter((r) => !r.order.held
    && ((state.lineActions.get(`${r.order.id}|${lineKey(r.line)}`) || []).length || returnable(r.order, r.line)));
  if (!held.length) return null;
  const labels = held.map((r) => positionLabel(r.line));
  const twice = (label) => labels.filter((l) => l === label).length > 1;
  return el('section', { class: 'svc-section svc-actions' },
    el('h4', {}, t('services.actions')),
    held.map((r, i) => el('div', { class: 'svc-action-row', 'data-position': `${r.order.id}|${lineKey(r.line)}` },
      r.line.itemId !== e.id || held.length > 1 || positionName(r.line)
        ? el('span', { class: 'muted' }, `${twice(labels[i]) ? `${labels[i]} \u00b7 ${r.order.id}` : labels[i]}:`) : null,
      actionButtons(r.order, r.line),
      returnable(r.order, r.line)
        ? el('button', {
          class: 'linkish svc-return', disabled: state.busy, onclick: () => giveBack(r.order, r.line),
        }, state.busy ? t('portal.returning') : t('portal.return'))
        : null,
      actionSentNote(r.order, r.line),
      actionPanel(r.order, r.line))));
}

// The states a position is still moving in: provisioned, waiting, being given back.
const LINE_OPEN = ['pending', 'blocked', 'running', 'returning', 'returnFailed'];

// entryParts is what a Marktleistung is made of, one row per part — the offering
// itself, every part it always brings, every option it offers — each with where it
// stands now: there, on its way, given back, or never taken. It is the pie spelled
// out: what the icon fills, and what it does not and why. A part the reader could
// add (one they do not hold and have not ordered again) carries the catalogue's
// basket control, as the catalogue does.
function entryParts(rel, e) {
  const by = itemsById(rel);
  const item = by[e.id];
  if (!item) return null;
  const newest = new Map();
  for (const r of e.refs) if (!newest.has(r.line.itemId)) newest.set(r.line.itemId, r.line);
  const rows = [{ id: e.id, kind: '' },
    ...offeringParts(rel, item, 'includes').map((p) => ({ id: p.id, kind: 'included' })),
    ...offeringParts(rel, item, 'options').map((p) => ({ id: p.id, kind: 'option' }))];
  const seen = new Set();
  const row = ({ id, kind }) => {
    if (seen.has(id)) return null;
    seen.add(id);
    const line = newest.get(id);
    const held = e.mine ? state.held.has(id) : !!(line && (line.status === 'done' || line.status === 'skipped'));
    let st;
    let label;
    if (line && LINE_OPEN.includes(line.status)) {
      st = line.status;
      label = t(`status.${line.status}`);
    } else if (held) {
      st = 'done';
      label = t('services.part.held');
    } else if (line && (line.status === 'done' || line.status === 'skipped')) {
      // Delivered once (or found already there), and no longer held: given back
      // through another order, or by an operator.
      st = 'returned';
      label = t('services.part.gone');
    } else if (line) {
      st = line.status;
      label = t(`status.${line.status}`);
    } else {
      st = 'none';
      label = kind === 'option' ? t('services.part.notChosen') : t('services.part.notHeld');
    }
    const offerable = e.mine && id !== e.id && !held && !(line && LINE_OPEN.includes(line.status))
      && state.held.has(e.id) && !orderedAlready(id);
    return el('div', { class: offerable ? 'svc-part offerable' : 'svc-part', 'data-part': id },
      el('span', { class: `dot ${st}` }),
      el('span', { class: 'svc-part-name' }, textOf((by[id] || {}).texts, id)),
      el('span', { class: 'svc-part-kind muted' },
        kind ? t(kind === 'option' ? 'services.part.option' : 'services.part.included') : ''),
      el('span', { class: `svc-part-state ${st}` }, label),
      el('span', { class: 'svc-part-act' }, offerable ? toggle(rel, id, kind === 'included') : null));
  };
  return el('section', { class: 'svc-section' },
    el('h4', {}, t('services.parts')),
    el('div', { class: 'svc-parts' }, rows.map(row)));
}

// entryOrders is the orders behind an entry, newest first, each with the positions
// of this entry. The ones still moving — a position open, a task waiting, something
// that can still be withdrawn — and the newest are shown; older, settled ones wait
// behind one button, so the history does not bury what is happening now.
function entryOrders(e) {
  const orders = [];
  for (const r of e.refs) if (!orders.includes(r.order)) orders.push(r.order);
  if (!orders.length) return el('p', { class: 'muted' }, t('services.noOrder'));
  const refsOf = (o) => e.refs.filter((r) => r.order === o);
  const moving = (o) => cancellable(o)
    || refsOf(o).some((r) => LINE_OPEN.includes(r.line.status) || tasksOf(o, r.line).length
      || state.editing === `${o.id}|${lineKey(r.line)}`);
  const shown = orders.filter((o, i) => i === 0 || moving(o));
  const older = orders.filter((o) => !shown.includes(o));
  const all = state.svcHistory === e.key;
  const block = (o) => el('div', { class: 'svc-order-block' },
    orderNote(o, e),
    el('ul', { class: 'lines' }, refsOf(o).map((r) => lineItem(o, r.line))));
  return el('section', { class: 'svc-section' },
    el('h4', {}, t('services.orders')),
    (all ? orders : shown).map(block),
    older.length
      ? el('button', {
        class: 'linkish svc-older', type: 'button',
        onclick: () => { harvest(); state.svcHistory = all ? '' : e.key; render(); },
      }, all ? t('services.olderHide') : fill(t('services.olderOrders'), older.length))
      : null);
}

// entryDetail is an entry opened: what it is and how it stands, what it is made of,
// what can be asked of it, and the orders behind it.
function entryDetail(rel, e, st) {
  const by = itemsById(rel);
  const since = (e.mine && state.held.get(e.id)) || (e.refs[0] && e.refs[0].order.createdAt);
  const state0 = st || { prog: { ready: 1, total: 1 }, label: '' };
  return el('div', { class: 'svc-detail' },
    el('div', { class: 'svc-detail-head' },
      pieIcon(by[e.id], state0.prog, state0.label),
      el('div', { class: 'svc-detail-title' },
        el('h3', {}, textOf((by[e.id] || {}).texts, e.id)),
        el('span', { class: 'muted' }, [
          state0.label,
          e.mine ? '' : `${t('services.for')} ${personName(e.who)}`,
          since ? fill(t('services.since'), new Date(since / 1e6).toLocaleDateString(locale)) : '',
        ].filter(Boolean).join(' · '))),
      el('div', { class: 'svc-link' }, linkButton())),
    entryParts(rel, e),
    entryActions(e),
    entryOrders(e));
}

// toggleEntry opens an entry, or closes the one open.
function toggleEntry(e) {
  harvest();
  state.svcOpen = state.svcOpen === e.key ? '' : e.key;
  state.info = '';
  render();
}

// servicesFilterBar narrows "my services": for whom, the phase, and a search. The
// search repaints the entries and not the bar, so the caret stays where it is
// while somebody types.
function servicesFilterBar(repaint) {
  const pick = (key, options, label) => el('select', {
    class: 'svc-filter', 'aria-label': label,
    onchange: (ev) => { state.svc[key] = ev.target.value; state.svcOpen = ''; render(); },
  }, options.map(([v, text]) => el('option', {
    value: v, ...(state.svc[key] === v ? { selected: 'selected' } : {}),
  }, text)));
  return el('div', { class: 'svc-bar' },
    pick('who', [['me', t('services.who.me')], ['others', t('services.who.others')], ['all', t('services.who.all')]],
      t('services.who')),
    pick('phase', [['', t('services.phase.all')], ['ready', t('services.phase.ready')],
      ['building', t('services.phase.building')], ['incomplete', t('services.phase.incomplete')],
      ['task', t('services.phase.task')],
      ['ended', t('services.phase.ended')]], t('services.phase')),
    el('input', {
      type: 'search', class: 'svc-find', value: state.svc.q,
      placeholder: t('services.find'), 'aria-label': t('services.find'),
      oninput: (ev) => { state.svc.q = ev.target.value; repaint(); },
    }));
}

// entryMeta is the line under an entry's name: its status, for whom where that is
// not the reader, and whether a task waits on it.
function entryMeta(e, st) {
  return [
    el('span', { class: `svc-state ${st.status}` }, st.status === 'done' ? t('services.ready') : st.label),
    st.meta && st.meta !== st.label ? el('span', {}, st.meta) : null,
    e.mine ? null : el('span', { class: 'svc-for' }, `${t('services.for')} ${personName(e.who)}`),
    st.tasks ? el('span', { class: 'svc-task' }, t('services.taskOpen')) : null,
  ];
}

// pieIcon is a Marktleistung's catalogue icon drawn as how far it is provisioned:
// the whole icon in grey, and over it the share that is ready in the catalogue's
// colour, filled clockwise like a pie. Full, it is the catalogue's own tile.
function pieIcon(item, prog, label) {
  const share = prog.total ? Math.round((prog.ready / prog.total) * 100) : 100;
  return el('span', {
    class: 'pie-icon', style: `--share:${share}%`, role: 'img', 'aria-label': label, title: label,
    'data-share': String(share),
  },
  el('span', { class: 'pie-grey' }, drawIcon((item && item.icon) || '', 1.5)),
  el('span', { class: 'pie-done' }, drawIcon((item && item.icon) || '', 1.5)));
}

// renderServicesList is "my services" for a catalogue in the tile layout: one row
// per entry, grouped under its heading, each with its catalogue icon as a pie of
// how far it is provisioned, how many of it are held, since when, and the order
// behind it; a row opened shows its actions, orders, positions and tasks.
function renderServicesList(rel, shown, open, lineOf) {
  const by = itemsById(rel);
  const groups = headingsHeld(rel, by, shown.map((x) => x.e.id), 'category');
  const nameOf = (id) => textOf((by[id] || {}).texts, id);
  const row = ({ e, st }) => {
    const found = e.mine ? lineOf.get(e.id) : null;
    // The row's X gives back the one position there is. Where somebody holds more
    // than one, it would have to pick, so it is not offered: each position is given
    // back on its own under the entry's actions (ADR-0570).
    const can = found && st.n <= 1 && returnable(found.order, found.line);
    const entry = e.mine ? state.heldEntry.get(e.id) : null;
    const newest = e.refs[0] && e.refs[0].order;
    const orderID = (entry && entry.orderId) || (found && found.order.id) || (newest && newest.id) || '';
    const since = (e.mine && state.held.get(e.id)) || (newest && newest.createdAt);
    const opened = state.svcOpen === e.key;
    return el('div', { class: opened ? 'svc-entry open' : 'svc-entry', 'data-entry': e.key },
      el('div', { class: 'svc-row' },
        pieIcon(by[e.id], st.prog, st.label),
        el('div', { class: 'svc-name' },
          el('button', {
            class: 'svc-open', 'aria-expanded': opened ? 'true' : 'false', onclick: () => toggleEntry(e),
          }, el('strong', {}, nameOf(e.id)), el('span', { class: 'svc-caret', 'aria-hidden': 'true' }, opened ? '▴' : '▾')),
          el('span', { class: 'muted svc-meta' }, entryMeta(e, st))),
        el('div', { class: 'svc-qty', 'data-label': t('services.col.qty') }, `${Math.max(st.n, 1)}×`),
        el('div', { class: 'svc-since', 'data-label': t('services.col.since') },
          since ? new Date(since / 1e6).toLocaleDateString(locale) : '—'),
        el('div', { class: 'svc-order', 'data-label': t('services.col.order') }, orderID || '—'),
        el('div', { class: 'svc-act' },
          can
            ? el('button', {
              class: 'sq', 'aria-label': t('act.cancelLines'), title: t('act.cancelLines'),
              disabled: state.busy, onclick: () => giveBack(found.order, found.line),
            }, 'X')
            : null,
          infoButton(e.id))),
      opened ? entryDetail(rel, e, st) : null);
  };
  const head = el('div', { class: 'svc-row svc-head', 'aria-hidden': 'true' },
    el('span', {}), el('span', {}, t('services.col.service')), el('span', {}, t('services.col.qty')),
    el('span', {}, t('services.col.since')), el('span', {}, t('services.col.order')), el('span', {}));
  const sorted = (list) => [...list].sort((a, b) => nameOf(a.e.id).localeCompare(nameOf(b.e.id), locale)
    || a.e.who.localeCompare(b.e.who));
  if (!shown.length) return el('p', { class: 'muted svc-none' }, t('services.noMatch'));
  return el('div', { class: 'svc-list' },
    head,
    groups.map((g) => el('section', { class: 'svc-group' },
      el('h3', { class: 'svc-heading' }, g.text || t('cat.none')),
      sorted(shown.filter((x) => filedUnder(by[rootOf(rel, x.e.id)], 'category') === g.key)).map(row))));
}

// renderServicesCascade is "my services" in the cascade: the catalogue's columns —
// heading, group, Marktleistung — read off the entries shown, each Marktleistung
// with its pie, and beside it, once one is chosen, what the list opens under a
// row: its actions, orders, positions and tasks.
function renderServicesCascade(rel, shown) {
  const by = itemsById(rel);
  const where = { heading: state.category, group: state.group, step: state.step };
  const choose = (next) => {
    if ('heading' in next) state.category = next.heading;
    if ('group' in next) state.group = next.group;
    if ('open' in next) state.svcOpen = next.open;
    if ('step' in next) state.step = next.step;
    state.info = '';
    render();
  };
  const ids = shown.map((x) => x.e.id);
  const inCat = shown.filter((x) => where.heading === null || filedUnder(by[x.e.id], 'category') === where.heading);
  const inGroup = inCat.filter((x) => where.group === null || filedUnder(by[x.e.id], 'productGroup') === where.group);
  const nameOf = (id) => textOf((by[id] || {}).texts, id);
  const sorted = [...inGroup].sort((a, b) => nameOf(a.e.id).localeCompare(nameOf(b.e.id), locale)
    || a.e.who.localeCompare(b.e.who));
  const chosen = shown.find((x) => x.e.key === state.svcOpen);
  // A narrow screen shows one column; with nothing chosen there is no fourth.
  if (!chosen && where.step > 2) where.step = 2;
  return el('div', {},
    where.step > 0
      ? el('div', { class: 'stepper' },
        el('button', {
          class: 'secondary step-back',
          onclick: () => choose({ step: Math.max(0, where.step - 1) }),
        }, `‹ ${t('step.back')}`))
      : null,
    el('div', { class: chosen ? 'cascade svc-cascade' : 'cascade three', 'data-step': String(where.step) },
      el('div', { class: 'col' },
        el('div', { class: 'colhead' }, t('col.category')),
        cell({
          text: t('cat.all'),
          open: where.heading === null,
          onOpen: () => choose({ heading: null, group: null, open: '', step: 1 }),
        }),
        // The headings of what is shown, not the whole catalogue's: this screen
        // answers "what do I have", and a heading with nothing of theirs under it
        // would be a column of other people's shelves.
        headingsHeld(rel, by, ids, 'category').map((c) => cell({
          text: c.text || t('cat.none'),
          open: where.heading === c.key,
          onOpen: () => choose({ heading: where.heading === c.key ? null : c.key, group: null, open: '', step: 1 }),
        }))),
      el('div', { class: 'col' },
        el('div', { class: 'colhead' }, t('col.group')),
        cell({
          text: t('group.all'),
          open: where.group === null,
          onOpen: () => choose({ group: null, open: '', step: 2 }),
        }),
        headingsHeld(rel, by, inCat.map((x) => x.e.id), 'productGroup').map((g) => cell({
          text: g.text || t('group.none'),
          open: where.group === g.key,
          onOpen: () => choose({ group: where.group === g.key ? null : g.key, open: '', step: 2 }),
        }))),
      el('div', { class: 'col' },
        el('div', { class: 'colhead' }, t('col.offering')),
        sorted.length ? sorted.map(({ e, st }) => cell({
          lead: pieIcon(by[e.id], st.prog, st.label),
          text: nameOf(e.id),
          meta: entryMeta(e, st),
          open: state.svcOpen === e.key,
          onOpen: () => choose({ open: state.svcOpen === e.key ? '' : e.key, step: state.svcOpen === e.key ? 2 : 3 }),
          trail: infoButton(e.id),
        })) : el('p', { class: 'muted' }, t('services.noMatch'))),
      chosen
        ? el('div', { class: 'col' },
          el('div', { class: 'colhead' }, t('services.col.detail')),
          entryDetail(rel, chosen.e, chosen.st))
        : null));
}

// repaintServices redraws the entries under the filter while somebody types into
// its search. The same two steps render() takes, and for the same reason: a
// correction's or an action's form is inside the entries, it does not survive its
// container being replaced, and a keystroke in the search must not empty a cost
// centre somebody is in the middle of fixing.
function repaintServices(node, body) {
  harvest();
  node.replaceChildren(body());
  mountConfigForms();
}

function renderServices() {
  const rel = state.release || {};
  const by = itemsById(rel);
  const open = building(state.orders, state.meID);
  // Which order granted each right, where one on this page still does — that is
  // what makes a return possible from here at all. It is deliberately not how the
  // reader's entries are found: the inventory is (ADR-0312).
  const lineOf = grantingLines(state.orders, state.meID);
  const entries = serviceEntries(rel).map((e) => ({ e, st: entryState(rel, e, open, lineOf) }));
  if (!entries.length) {
    return el('div', { class: 'empty' }, el('p', {}, t('services.none')));
  }
  const body = () => {
    const shown = entries.filter(({ e, st }) => entryMatches(rel, e, st));
    return tileLayout() ? renderServicesList(rel, shown, open, lineOf) : renderServicesCascade(rel, shown);
  };
  const bodyNode = el('div', { class: 'svc-body' }, body());
  const repaint = () => repaintServices(bodyNode, body);
  // Tasks the reader may answer on entries the filter hides: said, with the way
  // to them, so an approver reading their own services does not miss the order
  // waiting on them.
  const hidden = entries.filter(({ e, st }) => st.tasks && !entryMatches(rel, e, st)
    && e.refs.some((r) => tasksOf(r.order, r.line).some((x) => x.mayWork))).length;
  return el('div', {},
    servicesFilterBar(repaint),
    hidden
      ? el('p', { class: 'note svc-hidden-tasks' }, fill(t('services.tasksHidden'), hidden), ' ',
        el('button', {
          class: 'linkish',
          onclick: () => { state.svc = { who: 'all', q: '', phase: 'task' }; state.svcOpen = ''; render(); },
        }, t('services.showTasks')))
      : null,
    bodyNode,
    state.tasksTruncated ? el('p', { class: 'note' }, t('task.truncated')) : null,
    state.info && by[state.info] ? infoDialog(rel, by[state.info]) : null);
}

// filedUnder is the key one product is filed under for one of the two heading
// fields, trimmed — the same reading headingsOf groups by, so a product and the
// heading it is listed under cannot disagree about a space.
function filedUnder(item, field) {
  return ((item || {})[field] || '').trim();
}

// The brand mark, and the order it is looked for in: the shop mark the
// catalogue's appearance sets (ADR-0522, amendment of 2026-11-30), then the
// catalogue's own brand mark, then the operator's, then none at all.
//
// Nothing in the catalogue record says whether a mark exists — the file on the
// server is the fact, and a second copy of that fact is a second copy to be wrong
// after a restore that brought the record and not the image. So the page asks for
// the image and reads a 404 as "there is none", which is what the console already
// does with the instance's own (logo.js).
//
// The built-in Atlas glyph is deliberately *not* the last step, though the console
// falls back to it. This is a customer-facing page: when neither the catalogue nor
// the operator has a mark it shows none, rather than branding somebody's service
// catalogue with the name of the engine underneath it.
const INSTANCE_MARK = '/api/v1/settings/logo';
let mark = null;
// markChain is what is left to try after the source being shown fails, in order.
let markChain = [];

function renderMark() {
  // No catalogue and no sign-in to make: nothing to show a mark for.
  //
  // A sign-in screen is the exception, and deliberately so. It asks for a password
  // while no catalogue is resolved — that is what it is for — and a page asking
  // for a password while saying nothing about who is asking is the shape of a
  // phishing page. So it carries the instance's own mark, from the endpoint that
  // is public precisely because a sign-in screen has to be able to read it.
  if (!state.catalog && !state.needSignIn) return null;
  if (!mark) {
    // Rendered through an <img> and never inlined, so a script inside an uploaded
    // SVG has no context to run in; the server serves it sandboxed as well.
    // Decorative: the heading beside it already names the catalogue, or the shop
    // where there are several, so a screen reader that announced the mark too
    // would read it twice.
    mark = el('img', { class: 'mark', alt: '', 'aria-hidden': 'true' });
    mark.addEventListener('error', () => {
      const next = markChain.shift();
      if (next) mark.src = next;
      else mark.hidden = true;
    });
  }
  // Assigning src re-requests the image, and render runs on every repaint — so it
  // is assigned when the catalogue changes and not when the basket does.
  const want = state.catalog ? state.catalog.id : '';
  if (mark.dataset.for !== want) {
    mark.dataset.for = want;
    mark.hidden = false;
    const at = state.catalog ? `/api/v1/catalogs/${encodeURIComponent(state.catalog.id)}` : '';
    markChain = at ? [`${at}/logo`, INSTANCE_MARK] : [];
    mark.src = at ? `${at}/shop-logo` : INSTANCE_MARK;
  }
  return mark;
}

// --- The shell ---------------------------------------------------------------

// renderNav is the row every mockup screen carries: three destinations, the help
// affordance beside the first, and whoever is signed in at the far right.
function renderNav() {
  const go = (view) => () => {
    // "My services" opens on the product the catalogue stands at, so somebody
    // switching between "what can I order" and "what do I have" keeps their place.
    if (view === 'services' && state.view !== 'services' && state.offering) state.svcOpen = `me|${state.offering}`;
    // And back: an entry chosen in "My services" is no product chosen in the
    // catalogue, so a narrow screen goes back to the products, not to an empty
    // column of services.
    if (view === 'catalog' && state.step > 2 && !state.offering) state.step = 2;
    state.view = view;
    state.inBasket = false;
    state.info = '';
    render();
  };
  const link = (view, key) => el('button', {
    class: state.view === view && !state.inBasket ? 'navlink on' : 'navlink',
    'aria-current': state.view === view && !state.inBasket ? 'page' : null,
    onclick: go(view),
  }, t(key));

  return el('nav', { class: 'nav' },
    link('catalog', 'nav.catalog'),
    link('services', 'nav.services'),
    state.reports.team > 0 ? link('team', 'nav.team') : null,
    state.reports.organisations.length ? link('org', 'nav.org') : null,
    el('span', { class: 'spacer' }),
    el('span', { class: 'who' },
      // Whoever the order is for, named. A recipient that has been chosen, else
      // the person reading — and only where neither is known does it fall back to
      // saying "myself", which is what it said to everybody before: true, and true
      // of every reader alike, so it identified nobody.
      el('span', {}, whoLabel()),
      // The picture of whoever the label just named — the recipient when one was
      // picked out of the directory, else the reader. A recipient typed by hand is
      // not an id and has no picture; that falls back to the circle like any
      // account without one, which is the same answer and needs no special case.
      avatarNode(state.forWhom.trim() || state.meID)),
    // The round "?" goes to the handbook rather than opening a panel of its own:
    // the explaining is written there already, and a second copy would be a second
    // thing to keep true.
    //
    // It is the last thing in the row, past the person, and not beside the first
    // destination where the mockups drew it. There it read as a fourth
    // destination: a round button the same height as its neighbours, in the row
    // where everything else navigates the catalogue. At the far end it reads as
    // what it is — the corner that is about the reader rather than about what they
    // are reading.
    el('a', { class: 'help', href: '/handbuch.html', target: '_blank', rel: 'noopener',
      title: t('nav.help'), 'aria-label': t('nav.help'),
      style: 'display:flex;align-items:center;justify-content:center;text-decoration:none' }, '?'));
}

// avatarNode is the circle in the corner, and the picture once there is one
// (ADR-0368).
//
// The picture replaces the circle only after its bytes have arrived. Rendering an
// <img> straight away would put a browser's broken-image icon in the corner for
// every account without one — which is every account on the day this ships — and
// a 404 here is not a failure but the ordinary answer to "has this person chosen
// a picture".
function avatarNode(userID) {
  const circle = el('span', { class: 'avatar', 'aria-hidden': 'true' }, '\u25cb');
  const id = String(userID || '').trim();
  if (!id) return circle;
  const img = el('img', {
    class: 'avatar', alt: '',
    onload: () => { if (circle.isConnected) circle.replaceWith(img); },
  });
  img.src = `/api/v1/users/${encodeURIComponent(id)}/avatar`;
  return circle;
}

// whoLabel is the name in the corner: the chosen recipient, else the reader, else
// the word that names neither.
//
// The order matters and is not arbitrary. Once somebody is ordering in another
// person's name, *that* is the fact the corner has to carry — it is the thing that
// makes the next click place an order somebody else will hold, and it must not be
// behind the reader's own name.
function whoLabel() {
  return state.forWhomLabel.trim() || state.meName || t('for.self');
}

// --- Ordering in somebody else's name ---------------------------------------
//
// The mockups' "Bestellen für: [Person suchen]". It was a plain field, on the
// reasoning that a person search would answer for everybody in the estate and so
// amount to shipping an organisation chart.
//
// That reasoning was wrong, and it is worth saying why rather than quietly
// changing it: Atlas already serves exactly this list, to any authenticated
// caller, at GET /api/v1/principals — the directory every member and assignee
// picker reads (ADR-0073). It carries a type, an opaque id
// and a display name, and deliberately nothing else: no address, no roles, no
// reporting line. There is no hierarchy in it to disclose, which is what an
// organisation chart *is*. Refusing to use it here did not withhold anything; it
// only made this one field harder to use than every other picker in the product.
//
// What the field is still gated on is the role, because that is a different
// question — not who may be *seen*, but whose name an order may carry
// (ADR-0349).

// peopleMatching is the suggestion list for what has been typed so far.
//
// Over the display name and the id: somebody who knows the id types it, and
// somebody who does not types a name. Capped, because a list longer than a screen
// is not read, and because a query matching four hundred people is a query that
// has not narrowed anything yet.
function peopleMatching(q) {
  const needle = q.trim().toLowerCase();
  if (!needle) return [];
  const hits = state.people.filter((e) => e.name.toLowerCase().includes(needle)
    || e.id.toLowerCase().includes(needle));
  // Once the field holds exactly one person's name there is nothing left to
  // choose, and a list of one under the cursor is noise.
  if (hits.length === 1 && hits[0].name.toLowerCase() === needle) return [];
  return hits.slice(0, 20);
}

// What a keystroke in the recipient field redraws. Same reason as the catalogue
// search: a full render would replace the field being typed into and send the
// caret to the end of the name after every character.
let peopleNode = null;

function repaintPeople() {
  if (!peopleNode || !peopleNode.isConnected) return;
  paint(peopleNode, peopleBodies());
}

function peopleBodies() {
  if (!state.forWhomLabel.trim()) return [];
  const hits = peopleMatching(state.forWhomLabel);
  if (!hits.length) {
    // Not an error. A typed id, username or mail address resolves on the server
    // and will never appear in this list, so the message says what else works
    // rather than implying the name is wrong.
    return [el('p', { class: 'note' }, t('for.none'))];
  }
  return [el('div', { class: 'people' }, hits.map((e) => el('button', {
    class: 'person',
    // The field shows the name and the order carries the id. A display name is
    // not something the server can resolve, and an id is not something a person
    // can check — so each side gets the form it can use.
    onclick: () => { state.forWhom = e.id; state.forWhomLabel = e.name; render(); },
  }, e.name)))];
}

function renderForWhom() {
  // Not drawn at all for an account that may not use it. A field that answers 403
  // reads as a permission that failed rather than one somebody never had.
  if (!state.mayOrderForOthers) return null;
  peopleNode = el('div', {}, peopleBodies());
  return el('div', { class: 'forwhom' },
    el('label', { class: 'muted', for: 'forwhom' }, t('for.order')),
    el('div', { class: 'forwhomfield' },
      el('input', {
        id: 'forwhom', type: 'search', value: state.forWhomLabel,
        placeholder: t('for.search'), 'aria-label': t('for.order'),
        oninput: (e) => {
          // Both, because typing over a picked name un-picks it: what is sent must
          // never keep pointing at somebody whose name is no longer in the field.
          state.forWhomLabel = e.target.value;
          state.forWhom = e.target.value;
          repaintPeople();
        },
      }),
      peopleNode),
    state.forWhom.trim()
      ? el('button', {
        class: 'sq', title: t('for.clear'), 'aria-label': t('for.clear'),
        onclick: () => { state.forWhom = ''; state.forWhomLabel = ''; render(); },
      }, '\u2715')
      : null);
}

// renderActions is the row along the bottom. Which buttons it carries is the
// step, not the screen: the cascade offers the basket, the basket offers the
// order, and both offer the way back the mockups put on every screen.
function renderActions() {
  const count = state.basket.size;
  // "My services" fills the basket too, with what a held bundle is missing, so it
  // carries the way on to it; the basket itself lives in the catalogue view.
  if (state.view === 'services' && count && state.canOrder) {
    return el('div', { class: 'actions' },
      el('a', { class: 'backlink', href: '/index.html' }, t('act.back')),
      el('button', {
        class: 'primary',
        onclick: () => { state.view = 'catalog'; state.inBasket = true; state.info = ''; render(); },
      }, `${t('act.toBasket')} (${count})`));
  }
  if (state.view !== 'catalog') {
    return el('div', { class: 'actions' },
      el('a', { class: 'backlink', href: '/index.html' }, t('act.back')));
  }
  // On a product page of the tile layout the row is the page's own buttons: the
  // way back leads to the tiles, and the way to the basket puts the product in
  // first, so one button says "this one, and on to the order".
  const pageItem = !state.inBasket && state.productPage && state.release && tileLayout()
    ? itemsById(state.release)[state.productPage] : null;
  const adds = !!(pageItem && !isReference(pageItem) && orderableNow(pageItem)
    && !state.basket.has(pageItem.id));
  return el('div', { class: 'actions' },
    el('button', {
      class: 'secondary',
      onclick: () => {
        if (state.inBasket) { state.inBasket = false; render(); return; }
        if (pageItem) { state.productPage = ''; render(); return; }
        window.location.href = '/index.html';
      },
    }, t('act.back')),
    el('button', {
      class: 'secondary',
      disabled: !count || state.busy,
      onclick: () => { state.basket.clear(); state.inBasket = false; render(); },
    }, `${t('act.discard')} \u2715`),
    // No identity, no order — and the row says which, rather than carrying a
    // button that reaches the server and comes back refused. A control that is
    // offered and then fails teaches somebody that the page is broken; one that is
    // absent with a reason beside it teaches them what the mode is.
    state.canOrder
      ? (state.inBasket
        ? el('span', {},
          // Said rather than left to be discovered: a button that is disabled
          // without a sentence beside it reads as the page being broken.
          variantsMissing().length
            ? el('span', { class: 'muted', style: 'margin-right:8px' }, t('variant.missing'))
            : null,
          el('button', {
            class: 'primary',
            disabled: !count || state.busy || variantsMissing().length > 0,
            onclick: order,
          }, state.busy ? t('portal.ordering') : t('act.place')))
        : el('button', {
          class: 'primary',
          disabled: !count && !adds,
          onclick: () => {
            if (adds) state.basket.add(pageItem.id);
            state.productPage = '';
            state.inBasket = true; state.info = ''; render();
          },
        }, `${t('act.toBasket')}${count ? ` (${count})` : ''}`))
      : el('span', { class: 'muted', title: t('noid.hint') }, t('noid.title')));
}

// renderLoading stands where a screen will be until the first load has finished. With
// a failure it stays empty: the error above says what happened and offers the retry.
// --- Reports that name people (ADR-0515) ---

// reportPath is the route and query of the report on screen.
function reportPath(scope, extra) {
  const r = state.report;
  const q = new URLSearchParams();
  if (scope === 'org') q.set('catalog', r.catalog);
  if (r.from) q.set('from', r.from);
  if (r.to) q.set('to', r.to);
  q.set('lang', locale);
  for (const [k, v] of Object.entries(extra || {})) q.set(k, v);
  return `/api/v1/shop/${scope === 'org' ? 'organisation-report' : 'team-report'}?${q}`;
}

async function readPeopleReport(scope) {
  const r = state.report;
  r.loading = true;
  r.failed = false;
  render();
  try {
    r.data = await api(reportPath(scope));
    if (!r.from) r.from = r.data.from;
    if (!r.to) r.to = r.data.to;
  } catch {
    r.data = null;
    r.failed = true;
  }
  r.loading = false;
  render();
}

function verdictText(v) { return t(`verdict.${v}`); }

function shareText(v) {
  return v === null || v === undefined ? '—' : `${Math.round(v * 100)}\u00a0%`;
}

function renderPeopleReport(scope) {
  const r = state.report;
  // Opening the tab, or switching between the two, starts a fresh report.
  if (r.scope !== scope) {
    state.report = { scope, catalog: (state.reports.organisations[0] || {}).catalog || '',
      from: '', to: '', data: null, loading: false, failed: false };
    readPeopleReport(scope);
    return el('div', { class: 'empty', role: 'status' }, el('p', {}, t('report.loading')));
  }
  const field = (key, name) => el('label', { class: 'rp-field' }, t(key),
    el('input', { type: 'date', value: r[name] || '', onchange: (e) => { r[name] = e.target.value; } }));
  const orgPick = scope === 'org' && state.reports.organisations.length > 1
    ? el('label', { class: 'rp-field' }, t('report.catalog'),
      el('select', { onchange: (e) => { r.catalog = e.target.value; readPeopleReport(scope); } },
        state.reports.organisations.map((o) => el('option', {
          value: o.catalog, ...(o.catalog === r.catalog ? { selected: 'selected' } : {}),
        }, o.name))))
    : null;
  const head = el('div', { class: 'rp-period' },
    orgPick, field('report.from', 'from'), field('report.to', 'to'),
    el('button', { onclick: () => readPeopleReport(scope) }, t('report.show')),
    el('a', { class: 'rp-csv', href: reportPath(scope, { format: 'csv' }), download: '' }, t('report.csvHeld')),
    el('a', { class: 'rp-csv', href: reportPath(scope, { format: 'csv', kind: 'positions' }), download: '' },
      t('report.csvPositions')));
  const notice = el('p', { class: 'muted rp-notice' }, t('report.notice'));
  if (r.loading && !r.data) return el('div', {}, head, el('p', { class: 'muted' }, t('report.loading')));
  if (r.failed) return el('div', {}, head, el('p', { class: 'error' }, t('report.failed')));
  if (!r.data) return el('div', {}, head);
  const d = r.data;
  const tot = d.totals || {};
  const people = d.people || [];
  const kpi = (key, value, cls) => el('div', { class: 'rp-kpi' },
    el('div', { class: 'muted' }, t(key)), el('div', { class: `rp-v ${cls || ''}` }, String(value)));
  const kpis = el('div', { class: 'rp-kpis' },
    kpi('report.kpi.people', people.length),
    kpi('report.kpi.held', people.reduce((n, p) => n + (p.holdings || []).length, 0)),
    kpi('report.kpi.ordered', tot.ordered || 0),
    kpi('report.kpi.met', shareText(tot.metShare)),
    kpi('report.kpi.overdue', tot.overdue || 0, tot.overdue ? 'rp-bad' : ''));
  const peopleTable = el('table', { class: 'rp-table' },
    el('thead', {}, el('tr', {},
      el('th', {}, t('report.col.person')), el('th', {}, t('report.col.held')),
      el('th', { class: 'num' }, t('report.col.ordered')), el('th', { class: 'num' }, t('report.col.open')),
      el('th', { class: 'num' }, t('report.col.overdue')))),
    el('tbody', {}, people.map((p) => el('tr', {},
      el('td', {}, p.name),
      el('td', {}, (p.holdings || []).map((h) => h.name).join(', ') || '—'),
      el('td', { class: 'num' }, String(p.ordered)),
      el('td', { class: 'num' }, String(p.open + p.awaitingApproval)),
      el('td', { class: `num ${p.overdue ? 'rp-bad' : ''}` }, String(p.overdue))))));
  const positions = d.positions || [];
  const day = (ns) => (ns ? new Date(ns / 1e6).toLocaleDateString(locale) : '');
  const posTable = positions.length ? el('table', { class: 'rp-table' },
    el('thead', {}, el('tr', {},
      el('th', {}, t('report.col.date')), el('th', {}, t('report.col.person')),
      el('th', {}, t('report.col.product')), el('th', {}, t('report.col.level')),
      el('th', { class: 'num' }, t('report.col.lead')), el('th', {}, t('report.col.verdict')))),
    el('tbody', {}, positions.map((p) => el('tr', {},
      el('td', {}, day(p.orderedAt)), el('td', {}, p.recipientName), el('td', {}, p.name),
      el('td', {}, p.serviceLevel ? `${p.serviceLevel} (${p.deliveryDays})` : '—'),
      el('td', { class: 'num' }, (Math.round(p.leadDays * 10) / 10).toFixed(1)),
      el('td', { class: `rp-verdict rp-${p.verdict}` }, verdictText(p.verdict))))))
    : el('p', { class: 'muted' }, t('report.none'));
  return el('div', { class: 'rp' }, head, notice, kpis,
    el('h3', {}, t('report.people')), el('div', { class: 'rp-scroll' }, peopleTable),
    el('h3', {}, t('report.positions')), el('div', { class: 'rp-scroll' }, posTable));
}

function renderLoading() {
  if (state.error) return el('div', { class: 'empty' });
  return el('div', { class: 'empty', role: 'status', 'aria-live': 'polite' },
    el('p', {}, t('portal.loading')));
}

function currentView() {
  if (!state.loaded) return renderLoading();
  if (state.view === 'services') return renderServices();
  if (state.view === 'team' || state.view === 'org') return renderPeopleReport(state.view);
  return state.inBasket ? renderBasket() : renderCatalogue();
}

// paint replaces the page's children, dropping the ones that are not there.
//
// replaceChildren is not el(): it turns a non-node argument into a *text node*,
// so a `cond ? node : null` argument renders the word "null" on screen whenever
// the condition is false. This page has carried that since it was written — the
// error slot is conditional and there is usually no error, so a stray "null" sat
// under the header on every ordinary load.
//
// Filtering here rather than at each call site, because the next conditional
// child written the obvious way would reintroduce it.
function paint(root, ...children) {
  root.replaceChildren(...children.flat().filter((c) => c != null && c !== false));
}

// --- Links into the shop ---------------------------------------------------------
//
// A product, or an entry of "my services", has an address of its own, so it can be
// sent to somebody, bookmarked, or opened from a mail:
//
//   #/catalog                      the catalogue
//   #/product/<item>               a product: its page in the tile layout, its column
//                                  in the cascade; a part opens under its product
//                                  with its description
//   #/services                     "my services"
//   #/services/<item>              the reader's own entry for that Marktleistung
//   #/services/<item>/<principal>  the entry for somebody else
//   #/team, #/org                  the two reports
//
// The address follows the page as it is used (syncRoute, from render), and the page
// follows the address when it is opened or changed by hand (applyRoute). A link
// opened before the catalogue is read is applied once it is (load).

const enc = encodeURIComponent;

// routeOf is the address of what the page shows now, or '' where there is none to
// give (the basket is somebody's own, half-made order).
function routeOf() {
  if (state.inBasket) return '';
  if (state.view === 'services') {
    const key = state.svcOpen || '';
    const cut = key.indexOf('|');
    if (cut < 0) return '#/services';
    const who = key.slice(0, cut);
    const id = key.slice(cut + 1);
    return who === 'me' ? `#/services/${enc(id)}` : `#/services/${enc(id)}/${enc(who)}`;
  }
  if (state.view === 'team' || state.view === 'org') return `#/${state.view}`;
  const item = state.productPage || state.info || state.offering;
  return item ? `#/product/${enc(item)}` : '#/catalog';
}

// openItem shows one product where the layout keeps it, as a search hit does: its
// page or its column, and a part under the product it belongs to with its
// description open.
function openItem(id) {
  const rel = state.release || {};
  const by = itemsById(rel);
  if (!by[id]) return false;
  const root = rootOf(rel, id);
  const item = by[root] || {};
  state.view = 'catalog';
  state.inBasket = false;
  state.query = '';
  if (tileLayout()) {
    state.productPage = root;
  } else {
    state.category = (item.category || '').trim();
    state.group = (item.productGroup || '').trim();
    state.offering = root;
    state.step = 3;
  }
  state.info = id === root ? '' : id;
  return true;
}

// applyRoute makes the page show what an address names. An address naming nothing
// this reader can see leaves them on the catalogue rather than on an empty screen.
function applyRoute(hash) {
  const parts = String(hash || '').replace(/^#\/?/, '').split('/').filter(Boolean).map((p) => {
    try { return decodeURIComponent(p); } catch { return p; }
  });
  const [head, a, b] = parts;
  state.info = '';
  state.inBasket = false;
  if (head === 'services') {
    state.view = 'services';
    state.svcOpen = a ? `${b || 'me'}|${a}` : '';
    // Somebody else's entry is not among the reader's own: the filter shows it.
    if (b) state.svc = { ...state.svc, who: 'all' };
    if (a) {
      // Not narrowed by a heading chosen earlier, so the entry is in view.
      state.category = null;
      state.group = null;
      state.step = tileLayout() ? state.step : 3;
    }
    return;
  }
  if ((head === 'team' && state.reports.team > 0) || (head === 'org' && state.reports.organisations.length)) {
    state.view = head;
    return;
  }
  state.view = 'catalog';
  if (head === 'product' && a && openItem(a)) return;
  state.productPage = '';
  state.offering = '';
}

// syncRoute writes the address of what the page shows. A new product page, a new
// view or a new entry is a step the browser's back button undoes; anything finer
// (the columns of the cascade, a description opened) replaces the address in place,
// so back does not walk through every click.
let routeStep = '';
function syncRoute() {
  if (!state.loaded || state.needSignIn) return;
  const want = routeOf();
  if (!want || location.hash === want) return;
  const step = `${state.view}|${state.productPage}|${state.svcOpen}`;
  try {
    if (step !== routeStep && location.hash) history.pushState(null, '', want);
    else history.replaceState(null, '', want);
  } catch { /* a page without history (a sandboxed frame) keeps its address */ }
  routeStep = step;
}

// A link opened by hand, and the browser's back and forward.
function followAddress() {
  if (!state.loaded || location.hash === routeOf()) return;
  applyRoute(location.hash);
  routeStep = `${state.view}|${state.productPage}|${state.svcOpen}`;
  render();
}
window.addEventListener('hashchange', followAddress);
window.addEventListener('popstate', followAddress);

// linkButton copies the address of what the page shows, for the product page and
// an opened entry of "my services".
function linkButton() {
  const note = el('span', { class: 'muted link-note', role: 'status' });
  return el('span', { class: 'link-copy' },
    el('button', {
      class: 'linkish', type: 'button',
      onclick: async () => {
        const url = `${location.origin}${location.pathname}${location.search}${routeOf()}`;
        note.textContent = (await copyText(url)) ? t('link.copied') : t('link.copyFailed');
      },
    }, t('link.copy')),
    note);
}

// --- Keeping the page current --------------------------------------------------
//
// The shop is a page people leave open, and what it shows moves without them: an
// approval is given, a position is provisioned, a task arrives. Every thirty
// seconds, while the page is in view, it reads the orders, the tasks and what the
// reader holds again; every tenth time, and only with an empty basket, the
// catalogue too (one release per catalogue, so a new publish is picked up).
//
// It redraws only when that disturbs nobody: not while something is being sent, a
// form or a description is open (a correction, an action, a task, the basket, an
// information panel) or the focus is in a field. Then the redraw waits for the next quiet moment. A refresh that fails
// keeps what the page shows; one that finds the session gone asks for a sign-in.

const REFRESH_MS = Number(window.__shopRefreshMs) || 30000;
const CATALOGUE_EVERY = 10;
let refreshCount = 0;
let refreshing = false;
let repaintOwed = false;

function quietForRepaint() {
  if (state.busy || state.editing || state.acting || state.taskOpen || state.inBasket || state.info) return false;
  const a = document.activeElement;
  if (a && a !== document.body && a.closest && a.closest('#app')
    && a.matches('input, textarea, select, [contenteditable="true"]')) return false;
  return true;
}

async function refresh() {
  if (refreshing || !state.loaded || state.needSignIn || document.hidden) return;
  if (state.busy) return;
  if (repaintOwed && quietForRepaint()) render();
  refreshing = true;
  refreshCount += 1;
  try {
    const catalogue = refreshCount % CATALOGUE_EVERY === 0 && !state.basket.size && !state.inBasket;
    await Promise.all([catalogue ? loadCatalogue() : null, loadOrdersAndTasks(), loadHeld()]);
    state.actionsAsked = new Set();
    if (quietForRepaint()) render();
    else repaintOwed = true;
  } catch (e) {
    if (e && e.status === 401) {
      state.needSignIn = true;
      state.signinError = 'signin.expired';
      render();
    }
  } finally {
    refreshing = false;
  }
}

let refreshTimer = null;
function startRefresh() {
  if (refreshTimer) return;
  refreshTimer = setInterval(refresh, REFRESH_MS);
}
// Back in view after a while: read now rather than at the next tick.
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });

// pageTitle is the heading beside the mark.
//
// A title the appearance sets comes first: it is the administrator naming the
// shop, and it is read like the layout, from the catalogue whose theme the page
// wears (ADR-0522, amendment of 2026-11-30). Without one, a shop that shows one
// catalogue is that catalogue and wears its name; a shop that shows several is
// none of them — the top-ranked one's name over every row read as though the
// other catalogues were part of it ("Microsoft 365: Kommunikation und
// Telefonie" above a row "Microsoft 365 für Mitarbeitende") — so it says "Shop".
function pageTitle() {
  const shop = t('portal.title');
  if (!state.catalog) return shop;
  const own = textOf((state.catalog.theme || {}).shopTitle, '');
  if (own) return own;
  if (state.catalogs.length > 1) return shop;
  return textOf(state.catalog.texts, shop);
}

function render() {
  const root = document.getElementById('app');
  if (!root) return;
  // Before the page is replaced, not after: a mounted form goes with its container,
  // and what was typed into it would go too.
  harvest();
  paint(root,
    el('header', {},
      el('div', { class: 'brand' },
        renderMark(),
        el('h1', {}, pageTitle())),
      el('div', { class: 'headright' },
        // The way back. This page is reached from Atlas' own menu and from a link in
        // a mail, and it is a page of its own rather than a view of the shell — so
        // without this the only way out is the browser's back button, and a visitor
        // who arrived by link has no back to press.
        el('a', { class: 'backlink', href: '/index.html' }, '\u2190 ', t('portal.back')),
        // One button per language this catalogue is kept in, and none at all where
        // there is only one: a switch with a single position is a control that
        // says something can be changed and then cannot.
        el('div', { class: 'langs' }, offeredLocales().length > 1
          ? offeredLocales().map((l) => el('button', {
            class: l === locale ? 'lang on' : 'lang',
            onclick: () => setLocale(l),
          }, l.toUpperCase()))
          : null))),
    // The header stands on the sign-in screen too — the mark says who is asking,
    // and the language switch has to be reachable before the sign-in, not after
    // it: a German-speaking visitor meeting an English form is the case this
    // page's whole message catalogue exists to avoid. Everything below the header
    // needs a session, so below the header there is nothing but the sign-in.
    ...(state.needSignIn ? [renderSignIn()] : [
      renderNav(),
      state.error ? el('p', { class: 'error' }, state.error,
        ' ', el('button', { onclick: load }, t('portal.retry'))) : null,
      state.view === 'catalog' ? renderForWhom() : null,
      el('h2', {}, t(state.inBasket ? 'basket.title'
        : state.view === 'services' ? 'nav.services'
            : state.view === 'team' ? 'nav.team'
              : state.view === 'org' ? 'nav.org' : 'nav.catalog')),
      currentView(),
      renderActions(),
    ]));
  // The page behind an open dialog stays where it is (infoDialog).
  document.body.classList.toggle('dialog-open', !!state.info);
  repaintOwed = false;
  syncRoute();
  // After the page exists. Fire and forget: the containers say they are loading
  // until this finishes, and a failure to load the runtime leaves a sentence rather
  // than an empty box.
  mountConfigForms();
}

// Escape closes the info dialog wherever the focus is.
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && state.info) {
    state.info = '';
    render();
  }
});

document.addEventListener('DOMContentLoaded', () => {
  document.documentElement.lang = locale;
  paintFromCache();
  render();
  load().catch((e) => {
    // A refusal is not a broken shop. The page is one people leave open, so the
    // session behind it runs out while it stands there, and the next load is the
    // same 401 the gate exists for — reported as a failure it is the original
    // defect one step later, with an HTTP status where the sign-in should be.
    if (e && e.status === 401) {
      state.needSignIn = true;
      state.signinError = 'signin.expired';
      forgetTheReader();
      loadSignInOptions().finally(render);
      return;
    }
    state.error = `${t('portal.failed')} ${e.message}`;
    render();
  });
});
