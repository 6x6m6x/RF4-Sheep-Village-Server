# rf4_server_simulator

[中文](README.md) · [English](README.en.md) · [Русский](README.ru.md) · [日本語](README.ja.md) · [Français](README.fr.md)

**Un simulateur de serveur local open source pour le jeu de pêche, maintenu par OpenFisherCommunity.**

Vivez une vie de pêche sur votre propre ordinateur : montage des cannes, choix des appâts, lancers et combats avec les poissons, mais aussi progression, artisanat, quêtes et collections. Le projet est destiné au jeu local, à l'apprentissage, à la recherche et à la collaboration communautaire, et peut également fonctionner sur un réseau local de confiance.

[Télécharger la version stable](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest) · [Essayer une version d'aperçu](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) · [Démarrage rapide](#démarrage-rapide) · [Communauté](#communauté) · [Documentation](docs/README.md)

> **Le projet est gratuit, open source et en développement actif.** Les mainteneurs ne facturent rien, ne vendent ni le serveur, ni des packs tout-en-un, ni des services d'installation, et n'acceptent ni paiements, ni dons, ni parrainages. Méfiez-vous de toute personne qui ferait payer en se réclamant du projet.
>
> Il s'agit d'un simulateur de serveur : le jeu lui-même n'est pas inclus. La version de client prise en charge actuellement est la **4.0.25034**.

## Ce que vous pouvez jouer dès maintenant

Voici les principales mécaniques et fonctionnalités déjà implémentées sur la branche `main`. La couverture exacte de chaque version stable ou d'aperçu est indiquée dans ses notes de version.

| Domaine | Mécaniques et fonctionnalités implémentées |
| --- | --- |
| **Pêche et exploration** | Les chaînes de pêche au flotteur, au fond, au leurre et en mer ; déplacements sur la carte, location de bateau, plusieurs cannes et montages multi-hameçons ; lancer, touches, ferrages, combats, mise en bourriche et remise à l'eau. |
| **Trouver et attirer les poissons** | Préférences d'appâts, conditions de touche selon la météo et le cycle jour/nuit, environnements de profondeur et de point de chute, répartition des poissons, amorce et PVA, chasse aux trophées, bancs de poissons au sonar sur les cartes marines. Certaines règles doivent être activées ou ajustées dans la console d'administration. |
| **Matériel et artisanat** | Montage et démontage des bas de ligne, changement des hameçons de leurre, fabrication de bas de ligne et d'amorces, sauvegarde de modèles de recettes ; charge d'équipement, durabilité, usure due aux combats, diagnostic et réparation à l'atelier. |
| **Progression et défis** | Expérience de niveau, bonus de compétence et d'équipement, cadeaux de niveau supérieur, succès, quêtes de qualification et certaines quêtes d'événement, heures de pointe. |
| **Collections et archives** | Records de captures, encyclopédie des poissons rares, trophées de plan d'eau, récompenses par jalon d'espèce ; cartes à collectionner, album de cartes, vente de cartes et récompenses de plastification. |
| **Vie quotidienne et commerce** | Achats et retours en boutique, vente au marché aux poissons, commandes du café, nourriture et boissons avec récupération d'état, feux de camp, transformation, pièces jointes des courriels, stockage de la maison et coffres de butin. |
| **Aides en jeu** | L'assistant de recherche de poissons indique les espèces, les appâts et les zones ; l'assistant de matériel permet de choisir la protection en zone rouge pleine ou l'annonce de l'endurance. |
| **Administration locale** | Le lanceur démarre et arrête les services, affiche les journaux et lance le jeu ; la console d'administration Web gère les personnages, l'inventaire, les compétences, la boutique, les touches et les règles d'appâts, ainsi que le courrier. |

Pour le détail des mécaniques, des interrupteurs et de la portée prise en charge, consultez [Mécaniques de pêche](docs/gameplay.md), [Console d'administration](docs/admin-console.md) et le [centre de documentation](docs/README.md).

## Démarrage rapide

### Windows : télécharger et jouer

**Vous n'avez pas besoin d'installer Go ni de compiler le projet vous-même.**

1. Ouvrez [Releases](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest), téléchargez l'archive Windows x64 dont le nom se termine par `windows-amd64.zip` et extrayez-la entièrement ; ne choisissez pas `Source code`.
2. Préparez le client **4.0.25034** et suivez le fichier `快速开始.txt` fourni dans l'archive pour approuver le certificat local et configurer le fichier hosts. Voir le [guide du paquet Windows](docs/deploy.md#使用-windows-发布包) pour les détails.
3. Double-cliquez sur `启动服务器.cmd` ou lancez `bin\launcher.exe`. Ouvrez le [centre de contrôle local](http://127.0.0.1:9500/) et attendez que les services du jeu soient prêts. Les données locales sont initialisées au premier lancement.
4. Enregistrez le chemin de `rf4_x64.exe` dans le centre de contrôle, puis cliquez sur **Lancer le jeu**. Le même centre de contrôle donne accès à la console d'administration pour les personnages et les paramètres de jeu.

Pour essayer les fonctionnalités récemment fusionnées, choisissez sur la page [toutes les versions](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) une version marquée **Pre-release**. Les versions d'aperçu sont mises à jour plus souvent et peuvent contenir des changements moins largement validés. Sauvegardez vos données et votre configuration avant toute mise à jour ; voir [Données et sauvegardes](docs/deploy.md#数据).

### Docker ou déploiement depuis les sources

Depuis la racine du dépôt, démarrez le serveur avec Compose :

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

La console d'administration Docker est disponible à l'adresse `http://127.0.0.1:8080/`. Le client doit être configuré et démarré séparément. Voir le [guide Docker Compose](docker/README.md) pour les plateformes prises en charge, les sauvegardes et l'accès du client. Une [option mono-conteneur](DOCKER.md) est également disponible.

Pour compiler, configurer et démarrer manuellement, lisez le [guide de déploiement](docs/deploy.md).

## Avancement actuel

- **Boucle principale fonctionnelle** : connexion locale, cartes et personnages, montage du matériel, règlement des prises, progression et collections, échanges et artisanat, ainsi que la console d'administration sont reliés. Nous continuons à les affiner au fil du jeu réel.
- **En cours d'amélioration** : la sensation, les valeurs et la compatibilité des différents styles de pêche et combinaisons d'équipement, la couverture des événements et des autres systèmes secondaires, ainsi que la stabilité sur de longues sessions.
- **Limites connues** : certaines règles relèvent d'une simulation locale et ne reproduisent pas exactement les probabilités, l'écologie, l'économie ou l'ensemble des événements d'origine. Une réponse au niveau du protocole ne signifie pas que la mécanique correspondante est entièrement implémentée. Les autres versions de client n'ont pas été vérifiées.

Consultez les [notes de version](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases) pour les changements récents et les [Issues](https://github.com/OpenFisherCommunity/rf4_server_simulator/issues) pour les problèmes et les discussions. Les retours sur le jeu réel, les vérifications de mécaniques et les tests de non-régression sont les bienvenus.

## Communauté

| Canal | Accès |
| --- | --- |
| **Discord** | [Rejoindre OpenFisherCommunity](https://discord.gg/qaEQEG3TS) |
| **Groupe QQ 4** | `1134665746` |
| **Groupe QQ 5** | `1135201674` |
| Groupe QQ 1 | `379233540` (signalé comme complet dans les notes de version) |
| Groupe QQ 2 | `225460820` (signalé comme complet dans les notes de version) |
| Groupe QQ 3 | `1128152596` (signalé comme complet dans les notes de version) |
| Bogues et suggestions | [GitHub Issues](https://github.com/OpenFisherCommunity/rf4_server_simulator/issues) |

Les informations sur les groupes QQ proviennent des annonces de version du projet. Pour signaler un problème, indiquez la version du projet, la version du client et les étapes de reproduction, et joignez les journaux ou captures d'écran après avoir retiré les identifiants de compte, les jetons et les chemins personnels.

Les Pull Requests sont les bienvenues pour le code, la documentation et la couverture de tests. Lisez d'abord le [guide de contribution](CONTRIBUTING.md) ; les points d'entrée de développement et les conventions du dépôt sont décrits dans [CLAUDE.md](CLAUDE.md). Merci à toutes les personnes qui envoient du code, participent aux tests, signalent des problèmes et aident à vérifier les corrections.

## Documentation

- **Jouer et déployer** : [Guide de déploiement](docs/deploy.md) · [Docker Compose](docker/README.md) · [Docker mono-conteneur](DOCKER.md)
- **Jeu et administration** : [Mécaniques de pêche](docs/gameplay.md) · [Console d'administration](docs/admin-console.md) · [Commandes du café](docs/cafe_orders.md)
- **Développement et diagnostic** : [Architecture](docs/architecture.md) · [Index des mécaniques](docs/mechanism-map.md) · [Flux de débogage](docs/debugging-workflow.md)
- **Index complet** : [Centre de documentation](docs/README.md)

## Star History

Si le projet vous est utile, pensez à lui donner une Star ou à le partager avec des personnes qui aiment la pêche et l'open source.

<a href="https://www.star-history.com/#OpenFisherCommunity/rf4_server_simulator&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" />
    <img alt="Courbe de croissance des Stars de rf4_server_simulator (style dessiné à la main)" src="https://api.star-history.com/svg?repos=OpenFisherCommunity/rf4_server_simulator&amp;type=Date&amp;theme=light" width="800" />
  </picture>
</a>

## Licence et portée du projet

Distribué sous [licence MIT](LICENSE). Ce projet est destiné au jeu local, à l'apprentissage, à la recherche et aux échanges sur un réseau local de confiance ; il ne vise ni l'exploitation d'un serveur privé ni un service commercial, et ne fournit ni le jeu ni des ressources de client non autorisées. Respectez les lois applicables, les conditions d'utilisation du jeu et les exigences des ayants droit.

## Gestionnaire de mods

Nous travaillons également sur un [gestionnaire de mods](https://github.com/OpenFisherCommunity/OFCM) au stade de brouillon, en amélioration continue. Les contributeurs open source et les auteurs de mods sont invités à aider à l'améliorer ou à développer des fonctionnalités à partir de celui-ci.
