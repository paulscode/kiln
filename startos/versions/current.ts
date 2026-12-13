import { VersionInfo } from '@start9labs/start-sdk'

// The version below is the only place Kiln's version is written. The Makefile,
// the Dockerfile (and so `kilnd version`) and the builds/<version>/ folder all
// read it through scripts/version.sh, which expects the line exactly in the
// form `  version: '<upstream>:<revision>',`.
export const current = VersionInfo.of({
  version: '0.1.0:0',
  releaseNotes: {
    en_US: `Initial release.

- Turns this server into a native build node for docker buildx. Builds for this server's CPU architecture run here on real hardware instead of under emulation on your workstation, and the build cache stays warm between builds.
- Works with what you already use: docker buildx build and start-cli s9pk pack need no changes.
- Workstations connect over mutual TLS. Each one gets its own certificate from the dashboard and can be revoked on its own.
- The dashboard shows running builds with live logs, build history, and the cache's disk usage with tools to trim it.
- Builds can be capped in CPU and memory, or paused, so they do not starve the other services on this server.
- Requires StartOS 0.4.3 or newer.
- Packaged for x86_64, aarch64 and riscv64. The riscv64 build has not yet run on real hardware; reports from testers are welcome at https://github.com/paulscode/kiln/issues`,
    es_ES: `Versión inicial.

- Convierte este servidor en un nodo de compilación nativo para docker buildx. Las compilaciones para la arquitectura de CPU de este servidor se ejecutan aquí, en hardware real, en lugar de bajo emulación en tu equipo de trabajo, y la caché de compilación se conserva entre compilaciones.
- Funciona con lo que ya usas: docker buildx build y start-cli s9pk pack no necesitan cambios.
- Los equipos de trabajo se conectan mediante TLS mutuo. Cada uno recibe su propio certificado desde el panel y puede revocarse por separado.
- El panel muestra las compilaciones en curso con registros en directo, el historial de compilaciones y el uso de disco de la caché, con herramientas para reducirla.
- Las compilaciones pueden limitarse en CPU y memoria, o pausarse, para que no dejen sin recursos a los demás servicios de este servidor.
- Requiere StartOS 0.4.3 o posterior.
- Empaquetado para x86_64, aarch64 y riscv64. La versión para riscv64 aún no se ha ejecutado en hardware real; se agradecen los informes de quienes la prueben en https://github.com/paulscode/kiln/issues`,
    de_DE: `Erste Veröffentlichung.

- Macht diesen Server zu einem nativen Build-Knoten für docker buildx. Builds für die CPU-Architektur dieses Servers laufen hier auf echter Hardware statt unter Emulation auf Ihrem Arbeitsrechner, und der Build-Cache bleibt zwischen den Builds erhalten.
- Funktioniert mit dem, was Sie bereits verwenden: docker buildx build und start-cli s9pk pack brauchen keine Änderungen.
- Arbeitsrechner verbinden sich über gegenseitiges TLS. Jeder erhält im Dashboard ein eigenes Zertifikat und kann einzeln widerrufen werden.
- Das Dashboard zeigt laufende Builds mit Live-Protokollen, den Build-Verlauf und die Speicherbelegung des Caches, samt Werkzeugen, um ihn zu verkleinern.
- Builds lassen sich in CPU und Arbeitsspeicher begrenzen oder pausieren, damit sie den anderen Diensten auf diesem Server nicht die Ressourcen nehmen.
- Erfordert StartOS 0.4.3 oder neuer.
- Paketiert für x86_64, aarch64 und riscv64. Der riscv64-Build ist noch nicht auf echter Hardware gelaufen; Rückmeldungen von Testern sind willkommen unter https://github.com/paulscode/kiln/issues`,
    pl_PL: `Pierwsze wydanie.

- Zamienia ten serwer w natywny węzeł budowania dla docker buildx. Budowania dla architektury procesora tego serwera są wykonywane tutaj, na prawdziwym sprzęcie, zamiast pod emulacją na Twojej stacji roboczej, a pamięć podręczna budowania jest zachowywana między budowaniami.
- Działa z tym, czego już używasz: docker buildx build i start-cli s9pk pack nie wymagają żadnych zmian.
- Stacje robocze łączą się przez wzajemne TLS. Każda otrzymuje w panelu własny certyfikat i może zostać unieważniona osobno.
- Panel pokazuje trwające budowania z logami na żywo, historię budowań oraz miejsce na dysku zajmowane przez pamięć podręczną, wraz z narzędziami do jej zmniejszania.
- Budowaniom można ograniczyć procesor i pamięć albo je wstrzymać, aby nie zabierały zasobów innym usługom na tym serwerze.
- Wymaga StartOS 0.4.3 lub nowszego.
- Pakiet dla x86_64, aarch64 i riscv64. Wersja dla riscv64 nie była jeszcze uruchamiana na prawdziwym sprzęcie; zgłoszenia od testerów są mile widziane na https://github.com/paulscode/kiln/issues`,
    fr_FR: `Première version.

- Fait de ce serveur un nœud de build natif pour docker buildx. Les builds pour l’architecture de processeur de ce serveur s’exécutent ici, sur du vrai matériel, plutôt que sous émulation sur votre poste de travail, et le cache de build est conservé d’un build à l’autre.
- Fonctionne avec ce que vous utilisez déjà : docker buildx build et start-cli s9pk pack ne demandent aucun changement.
- Les postes de travail se connectent en TLS mutuel. Chacun reçoit son propre certificat depuis le tableau de bord et peut être révoqué séparément.
- Le tableau de bord affiche les builds en cours avec leurs journaux en direct, l’historique des builds et l’espace disque occupé par le cache, avec des outils pour le réduire.
- Les builds peuvent être plafonnés en processeur et en mémoire, ou mis en pause, afin de ne pas priver les autres services de ce serveur.
- Nécessite StartOS 0.4.3 ou une version plus récente.
- Empaqueté pour x86_64, aarch64 et riscv64. La version riscv64 n’a pas encore tourné sur du vrai matériel ; les retours de testeurs sont les bienvenus sur https://github.com/paulscode/kiln/issues`,
  },
  migrations: {
    // Nothing to migrate: this is the first version.
    up: async ({ effects }) => {},
    down: async ({ effects }) => {},
  },
})
