# Guide de MesDrives

- [Clé de signature](#signature) : à faire une seule fois, avant le premier APK
- [Installer l'appli](#installer)
- [Identifiant client Google](#google) : facultatif mais recommandé
- [Voir et gérer vos fichiers](#fichiers)
- [Importer Google Photos](#importer-google-photos)
- [Les dossiers communs](#commun)
- [Vérifier mes clés](#cles)
- [Premiers essais](#essais)
- [Lire le dossier chiffré sur un PC](#pc)

> Ne collez jamais un mot de passe, un jeton ou une clé dans une discussion, un ticket ou un fichier du dépôt : ce dépôt est public.

<a name="signature"></a>

## Clé de signature

Android n'accepte une mise à jour que si elle est signée avec la même clé que la version installée. Cette clé doit rester secrète, et **si vous la perdez, vous ne pourrez plus mettre à jour l'appli** : il faudra la désinstaller et la configurer à nouveau.

### 1. Installer Java sur votre PC

Téléchargez et installez la version « LTS » depuis <https://adoptium.net>, puis ouvrez un **nouveau** terminal (sous Windows : PowerShell).

### 2. Créer la clé

Sous Windows (PowerShell), placez-vous d'abord dans vos documents :

```powershell
cd ([Environment]::GetFolderPath("MyDocuments"))
```

Créez ensuite la clé. La commande est la même sous Windows, macOS et Linux :

```bash
keytool -genkeypair -keystore mesdrives.p12 -storetype PKCS12 -alias mesdrives -keyalg RSA -keysize 4096 -validity 20000 -dname "CN=MesDrives"
```

`keytool` demande deux fois un mot de passe. Choisissez-en un long (20 caractères ou plus), sans accent, dans votre gestionnaire de mots de passe. Rien ne s'affiche pendant la saisie, c'est normal.

Ne changez pas `CN=MesDrives` : ce texte est visible dans l'APK publié, donc n'y mettez pas votre nom.

### 3. Sauvegarder la clé

Copiez le fichier `mesdrives.p12` à deux endroits sûrs (par exemple une clé USB et votre gestionnaire de mots de passe), et gardez son mot de passe. Ne mettez jamais ce fichier dans le dépôt.

### 4. Copier la clé dans le presse-papiers

Sous Windows (PowerShell) :

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes("$PWD\mesdrives.p12")) | Set-Clipboard
```

Sous macOS :

```bash
base64 -i mesdrives.p12 | pbcopy
```

Sous Linux, affichez le texte puis copiez-le :

```bash
base64 -w0 mesdrives.p12
```

### 5. Donner la clé à GitHub

Ouvrez <https://github.com/oregonox/SharedCloud/settings/secrets/actions> et créez deux secrets avec **New repository secret** :

| Name | Secret |
| --- | --- |
| `RELEASE_KEYSTORE_BASE64` | collez le contenu du presse-papiers |
| `RELEASE_KEYSTORE_PASSPHRASE` | le mot de passe choisi à l'étape 2 |

Ces secrets sont chiffrés : personne ne peut les relire, même dans un dépôt public. Copiez ensuite un autre texte pour vider le presse-papiers.

### 6. Lancer la compilation

L'APK est compilé à chaque commit sur `main`. Pour le lancer à la main : onglet **Actions**, workflow **APK**, bouton **Run workflow**.

<a name="installer"></a>

## Installer l'appli

1. Sur le téléphone, ouvrez <https://github.com/oregonox/SharedCloud/releases/latest>.
2. Téléchargez le fichier `.apk` et ouvrez-le.
3. Autorisez votre navigateur à installer des applis si Android le demande.

L'appli demande un verrouillage d'écran (code, schéma ou mot de passe). Une nouvelle version s'installe par-dessus l'ancienne, sans perdre la configuration.

<a name="google"></a>

## Identifiant client Google

Sans identifiant personnel, l'appli utilise celui de rclone. Il est partagé entre tous ses utilisateurs, donc lent, et Google et rclone sont en train de le retirer. En créer un est gratuit. Les noms exacts des boutons peuvent changer.

1. Ouvrez <https://console.cloud.google.com> et créez un projet, par exemple `MesDrives`.
2. Cherchez **Google Drive API** et activez-la.
3. Ouvrez **Google Auth Platform** (ou « Écran de consentement OAuth ») et cliquez sur **Commencer**. Indiquez un nom et votre e-mail, puis choisissez l'audience **Externe**.
4. Dans **Accès aux données**, ajoutez l'autorisation `https://www.googleapis.com/auth/drive`.
5. Dans **Audience**, cliquez sur **Publier l'application**. Si l'appli reste en mode « Test », Google coupe la connexion au bout d'une semaine. La validation par Google n'est pas nécessaire pour votre usage personnel. Si le bouton est grisé, Google demande d'abord une page d'accueil et une page de confidentialité dans **Branding** : une page web gratuite, par exemple sur GitHub Pages, suffit.
6. Dans **Clients**, créez un client OAuth de type **Application de bureau**.
7. Copiez l'**identifiant client** et le **code secret** dans l'assistant Google Drive de l'appli.

À la connexion, Google affiche « Google n'a pas validé cette application ». C'est normal, car c'est la vôtre : choisissez **Paramètres avancés**, puis continuez.

<a name="fichiers"></a>

## Voir et gérer vos fichiers

L'appli s'ouvre sur votre premier [dossier commun](#commun) s'il existe, sinon sur tous vos fichiers. Le menu du bas change de page :

- **Chiffrés** : les dossiers communs et vos autres dossiers chiffrés.
- **Drives** : tous vos fichiers réunis dans **Tout**, puis chacun de vos clouds et le téléphone. **Favoris** et **Hors connexion** y apparaissent dès que vous en avez.
- **Ajouter** : scanner un document, envoyer des fichiers ou créer un dossier, depuis n'importe quelle page. Si aucun dossier n'est ouvert, l'appli demande où les ranger.
- **Photos** : les photos et les vidéos de l'appareil photo et de vos clouds, et les autres dossiers du téléphone.
- **Paramètres**.

Dans **Chiffrés** et **Drives**, les boutons du haut passent d'un emplacement à l'autre.

L'affichage est le même que celui de [MesDrives pour Windows](WINDOWS.md).

Les **Paramètres** montrent de haut en bas :

- **L'état** : par exemple si vos photos sont sauvegardées, ou si des clés restent à vérifier. Une carte rouge signale un problème ; touchez son bouton pour en savoir plus.
- **Mes clouds** : la place utilisée dans chacun. Touchez un cloud pour l'ouvrir, se reconnecter, le renommer ou le retirer. **Ajouter un cloud** en connecte un autre. Vous pouvez connecter plusieurs comptes du même cloud : donnez à chacun un nom différent.
- **Réglages** : **Dossiers chiffrés**, **Photos**, **Libérer de la place**, **Fichiers et recherche**, **Ce téléphone** (accès aux fichiers, verrouillage, import et export) et **Aide**. Touchez une ligne pour l'ouvrir.

### Revenir à l'ancien affichage

L'affichage commun est récent. En cas de souci : **Paramètres**, **Ce téléphone**, **Sécurité et réglages**, puis activez **Ancien affichage**. Vos fichiers, vos connexions et le dossier commun ne changent pas. Le même réglage permet de revenir au nouvel affichage.

### Choisir ce que l'appli voit du téléphone

Au départ, elle ne voit rien. Touchez **Donner accès** sur la page d'accueil (ou allez dans **Paramètres** → **Ce téléphone** → **Fichiers du téléphone**), puis choisissez :

- **Autoriser tout le téléphone** : Android ouvre une page où vous activez l'accès. L'appli voit alors tous vos fichiers, sauf les données privées des autres applis.
- **Choisir un dossier** : l'appli ne voit que ce dossier. Vous pouvez en ajouter plusieurs. Android refuse Téléchargements et la mémoire entière.

Vous pouvez changer d'avis dans les Paramètres. **Retirer** enlève un dossier de la liste, sans rien supprimer.

### Les gestes

- **Ouvrir** : touchez un fichier. Les photos, les vidéos et les textes s'affichent dans l'appli, les autres fichiers dans l'appli adaptée. Sur une photo, glissez pour voir la suivante et touchez deux fois pour agrandir.
- **Sélectionner** : appui long sur un fichier, puis touchez les autres.
- **Copier ou déplacer** : sélectionnez, touchez **Copier** ou **Déplacer**, ouvrez le dossier de destination, puis **Coller ici**. Cela marche aussi d'un cloud à l'autre.
- **Ajouter** : le bouton **Ajouter**, en bas, crée un dossier ou envoie des fichiers du téléphone dans le dossier ouvert.

Un déplacement ne supprime l'original qu'une fois la copie terminée et vérifiée. Un transfert commencé continue quand l'appli est fermée ou verrouillée.

### Les photos

- **Mes photos** : **Photos**, en bas, montre les images et les vidéos de l'appareil photo du téléphone et toutes celles de vos clouds, dossiers chiffrés compris. Touchez-en une pour l'agrandir, puis glissez pour voir la suivante.
- **Autres dossiers** : ce bouton, en haut de la page, montre les autres dossiers du téléphone qui contiennent des photos : captures d'écran, WhatsApp, téléchargements… Touchez un dossier pour voir ses photos. Pour les avoir aussi dans **Mes photos**, activez **Montrer aussi dans Mes photos**, en haut du dossier. Une photo de ces dossiers qui a une copie dans un cloud affiché est aussi dans **Mes photos**.
- **Choisir ce que montre Mes photos** : touchez les trois points en haut, puis **Dossiers de Mes photos** (ou **Paramètres** → **Photos** → **Dossiers de Mes photos**). Cochez les dossiers du téléphone, les clouds et les dossiers chiffrés à afficher. La flèche à droite ouvre les sous-dossiers, pour n'en choisir que certains. Décocher ne supprime rien : ces photos restent visibles dans **Autres dossiers** et comptent toujours comme sauvegardées. Un nouveau cloud est affiché dès sa connexion. Une photo qui existe à deux endroits reste affichée si l'un des deux est coché. **Réglages de départ** remet l'appareil photo et tous les clouds. Ce choix vaut pour cet appareil seulement.
- **Photo ouverte** : glissez à gauche ou à droite pour changer de photo, touchez une fois pour cacher les boutons, deux fois pour agrandir, et glissez vers le bas pour fermer. Les boutons du bas permettent de la **partager**, de la mettre en **favori**, de la ranger dans un **album**, de la **modifier** ou de la **supprimer**.
- **Modifier une photo** : touchez **Modifier**, puis déplacez les coins ou les bords du cadre. Les boutons **Carré**, **4:3**… donnent une forme précise. On peut aussi tourner la photo ou l'inverser comme dans un miroir. **Enregistrer** crée une copie, « IMG_1234 (modifiée).jpg », dans le même dossier et avec la même date. La photo d'origine ne change jamais.
- **Vidéos** : elles portent un petit triangle. Touchez-en une : elle se lit dans l'appli, même si elle vient d'un cloud ou d'un dossier chiffré. Touchez l'écran pour montrer ou cacher les boutons, et faites glisser le curseur pour avancer ou reculer. Une vidéo chiffrée est déchiffrée au fur et à mesure, sans copie lisible sur l'appareil. Si une vidéo ne se lit pas, touchez **Autre appli**. **Filtrer** peut montrer seulement les photos ou seulement les vidéos.
- **Années, Mois, Jours** : les boutons du bas changent la taille des groupes. Vous pouvez aussi pincer l'écran avec deux doigts : resserrez-les pour voir plus de photos, écartez-les pour les voir en plus grand. Touchez une année pour voir ses photos. La date des photos affichées est écrite en haut.
- **Aller vite à une date** : faites défiler un peu, puis tirez la poignée blanche à droite. Le mois s'affiche à côté. Ou touchez les trois points, puis **Aller à une date**.
- **Filtrer** : le bouton rond, en bas à droite, permet de voir seulement les photos **sauvegardées** dans un cloud ou **pas sauvegardées**, un type, un lieu, un dossier, un album ou vos favoris. On y trouve aussi les groupes par **Semaine** ou **Sans dates**, **Classer par dossier** et l'ordre. Les filtres actifs sont écrits en haut : touchez-en un pour le retirer.
- **Souvenirs** : en haut de la page, l'appli montre les photos prises le même jour les années passées, ou la même semaine s'il n'y en a pas. La croix les masque ; **Paramètres** → **Photos** → **Souvenirs** les remet.
- **Nuage jaune barré** : cette photo n'est encore dans aucun cloud. Ce petit logo apparaît dès qu'un cloud est connecté et que l'appli a fini de chercher vos photos. Sans connexion, il n'est pas affiché.
- **Sélectionner un groupe** : appuyez longtemps sur une photo, puis touchez la case à droite de la date.
- **Supprimer** : si la même photo existe ailleurs, l'appli demande ce qu'il faut supprimer. **Seulement sur ce téléphone** garde les copies des clouds. **Partout** supprime aussi ces copies. L'appli prévient quand une photo choisie n'a pas de copie dans un cloud.
- **Albums** : sélectionnez des photos, touchez les trois points, puis **Ajouter à un album**. Pour les voir, touchez les trois points en haut, puis **Albums**. Un album ne déplace et ne copie rien : supprimer l'album garde les photos. Avec un [dossier commun](#commun), les albums sont les mêmes sur tous vos appareils.
- **Un seul dossier** : ouvrez-le, touchez les trois points en haut, puis **Affichage photo**. **Affichage liste** revient à la liste.

Une photo est « sauvegardée » si l'appli trouve en ce moment la même dans un de vos clouds : même nom, même taille et, selon le type de fichier, même date. Dans ce cas, elle n'apparaît qu'une fois. Si un cloud ne répond pas, ses copies ne comptent pas. Avant d'effacer des photos du téléphone, ouvrez quand même quelques copies.

La date est celle de la prise de vue : l'appli la lit dans le nom du fichier ou dans la photo elle-même. Si elle n'y est pas, c'est la date du fichier. Pour les photos des clouds, l'appli ne la lit qu'en Wi-Fi, peu à peu : certaines peuvent changer de place. La première fois qu'une photo d'un cloud s'affiche, elle est téléchargée : sans Wi-Fi, cela utilise votre forfait.

### Les miniatures

Pour que vos photos s'affichent tout de suite, MesDrives garde leurs petites images sur le téléphone. Elles y sont chiffrées, comme les fichiers hors connexion.

- Celles des photos qui sont encore sur le téléphone se font sans Internet, au moment de la sauvegarde.
- Celles des photos qui ne sont que dans un cloud sont préparées peu à peu, en Wi-Fi seulement. L'appli doit pour cela télécharger chaque photo une fois : avec des milliers de photos, cela représente beaucoup de données.
- Elles prennent 500 Mo au maximum. Quand c'est plein, les moins regardées sont effacées. Vos photos ne sont jamais touchées.
- **Paramètres** → **Photos** → **Miniatures** permet de changer cette limite, de mettre la préparation en pause, de tout effacer ou de ne plus rien garder.

### Faire de la place

Tout est dans **Paramètres** → **Libérer de la place**.

- **Photos déjà sauvegardées** : supprime du téléphone les photos et les vidéos qui ont déjà une copie dans un cloud. Choisissez leur âge, puis touchez **Libérer**. Juste avant de supprimer, MesDrives compare chaque photo avec sa copie. Si la copie manque ou est différente, la photo reste sur le téléphone. Cette suppression est définitive : il ne reste ensuite que la copie du cloud.
- **Gros fichiers et doublons** : cherche sur le téléphone et dans tous vos clouds.
  - **Gros fichiers** montre ceux de plus de 10 Mo.
  - **Doublons** montre les fichiers présents plusieurs fois au même endroit. **Choisir les copies en trop** en garde un de chaque. Vérifiez le choix, puis touchez la corbeille en haut.
  - « À vérifier » : ce cloud ne permet pas de comparer le contenu, par exemple dans un dossier chiffré. Seuls le nom, la taille et la date sont les mêmes. Ouvrez ces fichiers avant d'en supprimer un.
  - Un fichier présent sur le téléphone et dans un cloud n'est pas un doublon : c'est une sauvegarde.

### La corbeille du téléphone

Un fichier supprimé du téléphone reste 30 jours dans **Paramètres** → **Libérer de la place** → **Corbeille**. Juste après une suppression, **Annuler** le remet aussi à sa place.

- **Restaurer** : appuyez longuement sur le fichier, puis touchez la flèche en haut.
- La corbeille prend de la place. Pour en gagner tout de suite, touchez **Vider la corbeille**, ou cochez **Supprimer définitivement** au moment de supprimer.
- Les fichiers des clouds n'y vont pas. Google Drive, kDrive et Filen ont leur propre corbeille, sur leur site.
- Désinstaller MesDrives peut effacer une partie de la corbeille.

### Sauvegarder les photos automatiquement

1. **Paramètres** → **Photos** → **Sauvegarde des photos**.
2. Vérifiez le dossier des photos : `DCIM` est celui de l'appareil photo. **Ajouter un dossier** permet d'en choisir d'autres.
3. **Choisir un dossier** : le cloud ou le dossier chiffré qui recevra les copies. **Nouveau dossier** en crée un.
4. Choisissez **Toutes les photos** ou **Seulement les nouvelles**, puis touchez **Activer** en bas.

- **Quand ?** Quelques minutes après une nouvelle photo, même si l'appli est fermée. Android choisit le moment exact et peut attendre plus longtemps pour économiser la batterie. Ouvrir MesDrives lance la copie tout de suite.
- **Connexion** : seulement en Wi-Fi, sauf si vous cochez **Copier aussi avec les données mobiles**.
- **Rangement** : un dossier par mois, par exemple `2026-12`, selon la date de modification du fichier.
- **Rien n'est supprimé** : supprimer une photo du téléphone ne supprime pas sa copie, et l'inverse. Une copie supprimée du cloud n'est pas renvoyée.
- **Si les photos n'arrivent pas** : retournez dans **Sauvegarde des photos**, le problème y est écrit. Certains téléphones bloquent les applis en arrière-plan : dans les réglages d'Android, mettez la batterie de MesDrives sur **Sans restriction**.

Avant d'effacer des photos du téléphone, vérifiez toujours que quelques copies s'ouvrent. **Libérer de la place** compare ensuite chaque photo avec sa copie.

### Importer Google Photos

Google ne laisse pas les autres applis lire toutes vos photos. Il peut par contre vous en préparer une copie, avec son service **Google Takeout**. MesDrives la range ensuite dans le dossier de votre choix, même chiffré.

**Avant de commencer**

- Connectez vos clouds, créez le [dossier commun](#commun) si vous en voulez un, et [vérifiez vos clés](#cles).
- Vérifiez la place. Chaque cloud du dossier commun reçoit toutes les photos. Google Photos et Google Drive partagent le même espace : si Google Drive fait partie du dossier commun, vos photos y seront deux fois tant que vous ne les avez pas supprimées de Google Photos.
- Avec beaucoup de photos, faites l'importation **sur le PC** : les fichiers de Google prennent autant de place que vos photos. Le résultat est visible aussi sur le téléphone.

**Étape 1 : demander la copie à Google**

1. **Paramètres** → **Photos** → **Importer Google Photos**, puis **Ouvrir Google Takeout**.
2. Touchez **Tout désélectionner**, puis cochez seulement **Google Photos**.
3. Tout en bas, **Étape suivante**. Gardez le format `.zip`. Google envoie ensuite un e-mail, parfois après quelques jours.
4. Téléchargez **tous** les fichiers `takeout-….zip` dans un même dossier. **Ne les décompressez pas.**

Google peut aussi les mettre dans Google Drive, s'il y reste assez de place. MesDrives sait les lire là-bas : rien n'est alors à télécharger vous-même.

**Étape 2 : importer**

1. Revenez dans **Importer Google Photos**, puis **Choisir le dossier** : celui des fichiers `.zip`. L'appli compte les photos et signale les fichiers qui semblent manquer.
2. Choisissez où copier les photos, puis touchez **Importer**.

- **Rangement** : un dossier par mois, comme pour la sauvegarde automatique, avec la date de prise de vue. Si une photo contient sa date, c'est celle-là qui compte, même si vous l'avez corrigée dans Google Photos.
- **Doublons** : une photo déjà présente dans le dossier choisi ou dans celui de la sauvegarde n'est pas copiée de nouveau.
- **Albums** : ils sont recréés dans MesDrives. Avec un [dossier commun](#commun), vos autres appareils les reçoivent aussi.
- **Pas importés** : la corbeille de Google Photos, les descriptions et les visages reconnus.
- **Durée** : elle dépend surtout de la vitesse d'envoi de votre connexion, et peut atteindre plusieurs jours. Vous pouvez fermer l'appli : l'importation reprend où elle en était. Sur le téléphone, elle attend toujours le Wi-Fi.

**Étape 3 : vérifier avant de supprimer**

Ne supprimez rien dans Google Photos tant que :

- l'appli n'affiche pas **Importation terminée** sans fichier abîmé ;
- le dossier commun n'est pas à jour dans tous ses clouds ;
- vous n'avez pas ouvert quelques photos et vidéos d'années différentes, sur le téléphone et sur le PC.

**Attention** : si l'appli Google Photos est installée sur le téléphone, y supprimer une photo sauvegardée la supprime aussi du téléphone.

### Enregistrer depuis une autre appli

Dans un mail, la galerie ou le navigateur, touchez **Partager**, puis **MesDrives**. Choisissez le dossier, même chiffré, puis **Enregistrer ici**. Le dernier dossier utilisé est proposé la fois suivante. Un texte ou un lien est enregistré dans un petit fichier texte.

### Lire des fichiers sans Internet

Appuyez longuement sur un fichier ou un dossier d'un cloud, touchez les trois points, puis **Garder hors connexion**. Une petite flèche apparaît sur son icône. Tout est réuni dans **Hors connexion**, en haut de la page **Drives**.

- **Mises à jour** : la copie suit les changements du cloud, en Wi-Fi sauf réglage contraire. Un fichier ajouté dans un dossier gardé est téléchargé aussi.
- **Sans Internet** : vous pouvez lire ces fichiers, pas les modifier. Ce que vous changez dans une autre appli n'est pas renvoyé dans le cloud.
- **Vie privée** : les copies sont chiffrées dans la mémoire privée de l'appli.
- **Place** : MesDrives s'arrête avant de remplir l'appareil. **Paramètres** → **Fichiers et recherche** → **Fichiers hors connexion** montre la taille de chaque copie et permet de les retirer. Cela ne supprime rien dans le cloud.

### Scanner un document

1. Ouvrez le dossier où ranger le document, même un dossier chiffré.
2. Touchez **Ajouter**, en bas, puis **Scanner un document**.
3. Prenez la photo, bien au-dessus de la feuille, puis validez-la dans l'appareil photo.
4. L'appli entoure la feuille. Si un coin est mal placé, faites-le glisser : une loupe aide à être précis. Touchez **Continuer**.
5. Choisissez l'aspect : **Couleur**, **Gris**, **Noir et blanc** ou **Photo** (sans retouche).
6. Pour une autre page, touchez **+ Page**. Vous pouvez aussi **Tourner**, **Reprendre** ou **Supprimer** la page affichée.
7. Touchez **Enregistrer**, donnez un nom : un seul PDF est créé dans le dossier.

- **Meilleur résultat** : une feuille claire sur une table foncée, avec une bonne lumière. Sur une table blanche, il faut plus souvent corriger les coins.
- **Vie privée** : tout se fait dans le téléphone. MesDrives efface ses photos dès que le PDF est enregistré ou le scan abandonné. L'appli d'appareil photo de certains téléphones peut garder sa propre copie dans la galerie : vérifiez-le si le document est confidentiel.
- **Scan interrompu** : si l'appli se ferme avant l'enregistrement, elle vous propose de continuer à la prochaine ouverture.
- **Sans connexion** : si l'enregistrement dans le cloud échoue, **Enregistrer ailleurs…** permet de garder le PDF sur le téléphone.
- Le texte du PDF est une image : il ne peut pas être copié ni recherché.

### Lire, modifier et signer un PDF

Sur le téléphone, touchez un PDF : il s'affiche dans MesDrives, même s'il est dans un dossier chiffré. Touchez une page pour l'agrandir. L'icône **Ouvrir avec…**, en haut, l'ouvre dans une autre appli.

Pour trouver un mot, touchez la loupe en haut : les flèches vont d'un résultat à l'autre.

Pour le changer, touchez **Modifier**, puis une ou plusieurs pages :

- **Tourner** : un quart de tour à chaque appui.
- **Déplacer** : au début, à la fin, ou à la position de votre choix.
- **Supprimer** : la flèche en haut annule le dernier changement.
- **Ajouter** : un autre PDF, une image, ou une feuille à scanner. Les pages arrivent après la page choisie, sinon à la fin.
- **Annoter** (une seule page choisie) : ouvre la page en grand, avec les outils ci-dessous.

| Outil | Ce qu'il fait |
|---|---|
| **Texte** | Écrit sur la page, par exemple dans un formulaire. **Date du jour** ajoute la date. |
| **Cocher** | Pose une coche ou une croix là où vous touchez. |
| **Surligner** | Glissez le doigt sur le texte : il reste lisible dessous. |
| **Dessiner** | Trait fin ou épais, pour entourer ou faire une flèche. |
| **Signer** | Dessinez votre signature avec le doigt, puis placez-la. |
| **Image** | Ajoute un tampon, un logo ou une photo. |

Touchez un ajout pour le déplacer, changer sa taille avec le rond bleu, ou le supprimer. Si un outil est allumé, touchez-le d'abord pour l'éteindre. Deux doigts agrandissent la page, ce qui aide à viser juste. Un doigt glissé vers le côté passe à la page suivante. Terminez par **OK**.

Touchez enfin **Enregistrer**. **Créer une copie** garde l'original ; **Remplacer l'original** est définitif. Deux options :

- **Réduire la taille** : utile pour un envoi par mail. Les photos et les scans en couleur deviennent un peu moins nets. Un PDF qui ne contient que du texte ne change presque pas.
- **Protéger par un mot de passe** : le PDF le demandera partout, dans MesDrives comme dans les autres applis. Si vous l'oubliez, le PDF est perdu. Donnez-le par un autre moyen que le message qui contient le PDF.

**Réunir plusieurs PDF ou images** : appui long sur le premier, touchez les autres, puis **Plus d'actions** (trois points) et **Réunir en un PDF**.

- **Signature** : c'est un dessin, pas une signature électronique certifiée. Certains documents officiels demandent un service certifié.
- **La garder** : si vous cochez la case, votre signature reste dans l'appli pour la prochaine fois. Pour l'oublier : touchez la signature sur la page, puis **Changer**, décochez la case et dessinez-en une nouvelle.
- **Vie privée** : tout se fait dans le téléphone. Les copies de travail sont effacées à la fermeture du PDF.
- **Limites** : le texte existant ne peut pas être réécrit, et le texte ajouté ne peut pas être copié ni recherché. Un ajout ne cache pas vraiment ce qui est dessous : ne l'utilisez pas pour masquer une information. Un PDF dont l'auteur interdit les changements peut seulement être lu. Au-delà de 150 Mo, l'enregistrement est refusé.
- **Si l'appli se ferme** avant l'enregistrement, les changements du PDF sont perdus, mais l'original reste intact.

### Les favoris

- **Ajouter** : appui long sur un fichier ou un dossier, **Plus d'actions** (trois points), puis **Ajouter aux favoris**. Une étoile apparaît sur son icône.
- **Retrouver** : **Favoris**, en haut de la page **Drives**, réunit vos favoris de tous les clouds et du téléphone.
- **Retirer** : même menu, **Retirer des favoris**. Le fichier n'est pas supprimé.

Un favori suit son fichier si vous le renommez ou le déplacez dans MesDrives. S'il a changé ailleurs, par exemple sur le site du cloud, l'appli indique **Introuvable**. Avec un [dossier commun](#commun), les favoris de vos clouds sont les mêmes sur tous vos appareils. Ceux qui sont dans le téléphone lui-même restent sur le téléphone.

<a name="liens"></a>

### Partager par un lien

Un lien est une adresse web qui permet à quelqu'un de voir et de télécharger un fichier ou un dossier, sans compte et sans mot de passe. Il ne peut rien modifier.

1. Appui long sur le fichier, **Plus d'actions** (trois points), puis **Partager par un lien…**.
2. **Créer le lien**, puis **Envoyer** ou **Copier**.

- **Arrêter** : **Paramètres** → **Fichiers et recherche** → **Liens de partage**, puis la croix. Le lien ne marche plus, le fichier reste dans votre cloud. Supprimer un fichier sans arrêter le partage retire le lien de cette liste.
- **Où** : sur Google Drive et kDrive. Pour Filen, créez le lien sur son site.
- **Fichiers chiffrés par MesDrives** : ils ne peuvent pas être partagés ainsi, car personne d'autre n'a vos clés. Copiez d'abord le fichier dans un dossier non chiffré.
- **Dossier** : tout ce que vous y ajouterez plus tard sera visible aussi.
- **Attention** : un lien peut être transmis à d'autres personnes. N'en créez pas pour un document sensible. La liste montre seulement les liens créés sur cet appareil.

### Rechercher

Touchez la loupe, puis tapez une partie du nom. Les accents, les majuscules et l'ordre des mots ne comptent pas.

- **Dans ce dossier** : cherche dans le dossier ouvert et dans tous ses sous-dossiers.
- **Partout** : cherche dans le téléphone, tous les clouds, les dossiers chiffrés et le dossier commun. Sur la page **Tout**, c'est automatique.

Les résultats arrivent au fur et à mesure et indiquent où se trouve chaque fichier. Avec beaucoup de fichiers, la première recherche peut prendre un moment. Pour aller à l'emplacement d'un résultat : appui long, puis **Plus d'actions** (trois points) et **Ouvrir le dossier qui le contient**.

La recherche se fait dans l'appli : ce que vous tapez n'est envoyé nulle part.

### Rechercher dans le contenu des documents

Au départ, MesDrives cherche seulement dans les noms. Pour chercher aussi dans le texte des documents :

1. **Paramètres** → **Fichiers et recherche** → **Chercher dans le contenu**.
2. **Ajouter un dossier**, ouvrez le dossier voulu, puis **Lire ce dossier**. Ses sous-dossiers sont compris.
3. Gardez MesDrives ouvert pendant la première lecture. Si vous le fermez, elle reprendra à la prochaine ouverture.

Ensuite, utilisez la loupe comme d'habitude. Les documents trouvés par leur texte sont sous **Dans le contenu**, avec un extrait et, pour un PDF, le numéro de la page. Sur le téléphone, un PDF s'ouvre directement au bon endroit.

- **Documents lus** : PDF, Word, Excel, PowerPoint, LibreOffice et fichiers texte, jusqu'à 60 Mo. Les anciens formats `.doc`, `.xls` et `.ppt` ne sont pas lus.
- **Scans** : le texte d'un scan ou d'une photo n'est pas trouvé, car c'est une image.
- **Connexion** : chaque fichier d'un cloud est téléchargé une fois, puis seulement s'il change. Sur le téléphone, c'est uniquement en Wi-Fi.
- **Vie privée** : le texte des documents est gardé chiffré sur l'appareil et n'est envoyé nulle part. C'est aussi vrai pour un dossier chiffré, mais seulement si vous le choisissez. **Retirer** un dossier efface ces textes, pas vos fichiers.

### Trier

Le tri actuel est écrit au-dessus des fichiers, par exemple « Nom · de A à Z ». Touchez-le pour le changer :

- **Nom** : les nombres sont classés comme il faut (« Photo 2 » avant « Photo 10 »).
- **Date de modification** ou **Date de création**.
- **Taille** ou **Type de fichier**.

Chaque tri existe dans les deux sens. **Dossiers d'abord** garde les dossiers en haut de la liste.

Pour la date de création, l'appli affiche « Créé le… » quand elle la connaît : Google Drive, kDrive et Filen la donnent. Sur le téléphone, c'est la date de prise de vue des photos ou la date d'arrivée du fichier. Sinon, la date de modification est utilisée.

<a name="commun"></a>

## Les dossiers communs

Un dossier commun est un dossier chiffré que MesDrives garde à l'identique dans plusieurs de vos clouds. Vous pouvez en avoir autant que vous voulez, et choisir les clouds de chacun. Par exemple : `Commun` partout, et `Photos` seulement dans Filen et kDrive.

### En créer un

1. Connectez vos clouds dans les **Paramètres**.
2. **Paramètres** → **Dossiers chiffrés** → **Dans plusieurs clouds (dossier commun)**. Si vous en avez déjà un, la ligne s'appelle **Un autre dossier commun**.
3. Donnez-lui un nom et cochez les clouds qui doivent l'avoir.
4. **Copier aussi dans les clouds que je connecterai plus tard** : laissez la case cochée si ce dossier doit aller partout, même dans un futur cloud.
5. Choisissez le cloud qui garde l'original. Vous travaillerez dans celui-ci, et les autres en reçoivent une copie.
6. Sauvegardez les deux mots de passe affichés. **Sans eux, les fichiers chiffrés sont perdus.** Ce sont les mêmes pour tous les clouds de ce dossier, mais chaque dossier commun a les siens : notez bien le nom du dossier à côté.

Sur Google Drive et kDrive, MesDrives chiffre les fichiers et leurs noms avant l'envoi. Sur Filen, il n'ajoute rien, car Filen chiffre déjà tout. Dans chaque cloud, le dossier `Commun` s'appelle `MesDrives`, et un autre s'appelle par exemple `MesDrives - Photos`. Ne les renommez pas et ne modifiez pas leur contenu depuis le site du cloud.

Un cloud ne répond pas ? Vous pouvez créer le dossier quand même : ce cloud recevra sa copie plus tard.

L'appli demande des mots de passe que vous n'avez plus ? Un ancien dossier du même nom existe déjà dans un cloud. Touchez **Je n'ai pas ces mots de passe** pour repartir avec de nouveaux. L'ancien dossier est gardé sous le nom `MesDrives (ancien)`.

### Changer les clouds d'un dossier

1. Ouvrez le dossier, touchez **Détails**, puis **Choisir les clouds**.
2. Cochez un cloud pour qu'il reçoive une copie. Décochez-le pour arrêter.
3. Si vous en décochez un, l'appli demande quoi faire de sa copie : la garder comme elle est, ou la supprimer de ce cloud. L'original n'est jamais touché.

Le cloud de l'original ne peut pas être décoché. Une copie gardée n'est plus mise à jour. Si vous recochez ce cloud plus tard, les fichiers que vous avez supprimés entre-temps reviendront.

### Supprimer un dossier

Ouvrez le dossier, touchez **Détails**, puis **Supprimer…**. Il y a deux choix :

- **Retirer de l'appli** : les fichiers restent dans vos clouds. Pour les revoir ici, il faudra vos deux mots de passe.
- **Supprimer dans tous les clouds** : l'original, les copies et leur `Corbeille` sont supprimés. Selon le cloud, ils passent d'abord par sa propre corbeille ou disparaissent tout de suite. Vos autres dossiers ne sont pas touchés.

Un cloud ne répond pas pendant la suppression ? L'appli le dit et garde le dossier dans la liste : touchez **Supprimer…** pour réessayer. L'original n'est supprimé qu'une fois toutes les copies parties.

Si un autre appareil utilise ce dossier, retirez-le aussi là-bas. Cet appareil affichera que le dossier n'existe plus, et il ne recréera rien. Un cloud que vous aviez décoché en gardant sa copie n'est pas concerné : supprimez cette copie sur le site du cloud.

### Comment les copies se font

- Elles partent seules après chaque changement fait dans l'appli, et sont vérifiées quand vous ouvrez l'appli.
- Si un cloud n'a pas assez de place, l'appli l'indique et les autres copies continuent.
- S'il n'y a pas d'Internet, elles reprennent plus tard.
- La ligne sous les boutons du haut dit si tout est à jour. Touchez **Détails** pour voir chaque cloud, lancer une copie ou choisir **Copier seulement en Wi-Fi**.

### Vos albums et favoris

Vos albums et les favoris de vos clouds sont gardés dans votre premier dossier commun (`Commun` si vous l'avez). Tous les appareils qui utilisent ce dossier ont donc les mêmes, et vous les retrouvez en changeant de téléphone. Ils sont protégés comme vos fichiers : seuls les noms des photos et des favoris y sont écrits, dans un dossier `Réglages` à côté de `Fichiers`.

Un changement part après quelques secondes. Les autres appareils le reçoivent en ouvrant l'appli, ou au bout d'une dizaine de minutes si elle est déjà ouverte. Pour ne pas attendre : **Paramètres** → **Dossiers chiffrés** → **Albums et favoris** → **Mettre à jour**. Deux albums du même nom sont réunis. Installez la même version de MesDrives partout.

Un favori n'apparaît que si son cloud est connecté sur l'appareil. Si vous n'utilisez pas de dossier commun, chaque appareil garde ses propres albums et favoris.

### Ce qu'il faut savoir

- Supprimer un fichier d'un dossier commun le supprime aussi des copies. Il y reste 30 jours dans un dossier `Corbeille`, à côté des fichiers. Il en va de même pour les anciennes versions des fichiers remplacés.
- Si vous retirez de l'appli le compte qui garde l'original, les copies s'arrêtent et MesDrives vous le dit. Reconnectez ce compte sous le même nom, ou retirez le dossier commun puis recréez-le avec un autre original et les mêmes mots de passe. Une copie ne devient jamais l'original toute seule : vos autres appareils utiliseraient encore l'ancien.
- Nouveau téléphone : connectez vos clouds, puis créez un dossier commun. L'appli montre ceux qui existent déjà : touchez-en un, puis donnez ses deux mots de passe.
- Plusieurs appareils en même temps : choisissez le même original et les mêmes clouds partout. Sinon, chacun remplacerait les changements des autres, ou recréerait une copie que vous avez supprimée.
- L'**ancien affichage** ne connaît que le premier dossier, `Commun`. Les autres y apparaissent comme des dossiers chiffrés simples, et leurs copies se mettent à jour quand vous revenez au nouvel affichage.

Pour lire un dossier commun sur un PC, suivez [Lire le dossier chiffré sur un PC](#pc) avec le dossier `MesDrives` (ou `MesDrives - Photos`…) au lieu de `Coffre`. Vos fichiers sont dans `Fichiers`.

<a name="cles"></a>

## Vérifier mes clés

Un dossier chiffré ne s'ouvre qu'avec ses deux mots de passe. Si vous changez de téléphone et que votre note est fausse, les fichiers sont perdus. Mieux vaut donc la vérifier pendant que tout va bien :

1. **Paramètres** → **Dossiers chiffrés** → **Vérifier mes clés**.
2. Recopiez **Mot de passe 1** et **Mot de passe 2** depuis l'endroit où vous les avez notés.
3. L'appli répond **C'est bon**, ou dit lequel est faux.

Tout se passe sur l'appareil : rien n'est envoyé, et l'appli ne retient que la date de la vérification. Si vous ne retrouvez pas les bons mots de passe, ne retirez surtout pas le dossier de l'appli. Copiez ses fichiers ailleurs, créez un nouveau dossier chiffré en notant bien ses mots de passe, puis remettez-y les fichiers.

<a name="essais"></a>

## Premiers essais

Utilisez d'abord des fichiers sans importance.

- [ ] L'appli demande la biométrie ou le code à l'ouverture.
- [ ] Accès au téléphone : essayer un dossier choisi, puis tout le téléphone.
- [ ] Google Drive : connexion, puis ouverture d'une photo et d'un document Google.
- [ ] kDrive : connexion ; le bon kDrive est trouvé, ou l'adresse collée est acceptée.
- [ ] Filen : connexion avec le code de double authentification.
- [ ] Pour chacun : copier un petit fichier, le retrouver sur le site web, puis le supprimer.
- [ ] Dossier chiffré : le créer, y copier un fichier, et vérifier sur le site web que son nom est illisible.
- [ ] Copier un fichier du téléphone vers le dossier chiffré, puis de là vers un autre cloud.
- [ ] Dossier commun : le créer, y copier un fichier, attendre « À jour », puis vérifier sur chaque site web que le dossier `MesDrives` est apparu.
- [ ] Dossier commun : supprimer ce fichier et vérifier que les copies se mettent à jour.
- [ ] Dossier commun : en créer un deuxième pour un essai, dans deux clouds seulement, puis le supprimer dans tous les clouds et vérifier sur les sites web.
- [ ] Recherche : chercher **Partout** un fichier de chaque cloud, puis ouvrir le dossier qui le contient.
- [ ] Photos : regrouper par jour, puis afficher celles qui ne sont pas sauvegardées.
- [ ] Photos : dans les trois points, **Dossiers de Mes photos**, décocher un cloud et un dossier chiffré : leurs photos passent dans **Autres dossiers**. Puis toucher **Réglages de départ**.
- [ ] Photos : vérifier que **Mes photos** montre celles de l'appareil photo, et **Autres dossiers** celles de WhatsApp et les captures d'écran.
- [ ] Photos : supprimer **Partout** une photo d'essai, puis vérifier le téléphone et le site du cloud.
- [ ] Photos : ouvrir une photo, la supprimer, puis toucher **Annuler**.
- [ ] Photos : lire une vidéo du téléphone, une vidéo d'un cloud et une vidéo d'un dossier chiffré, puis avancer avec le curseur.
- [ ] Photos : pincer l'écran pour passer des jours aux mois, puis aux années.
- [ ] Photos : modifier une photo, puis vérifier que l'original n'a pas changé.
- [ ] Paramètres : **Vérifier mes clés**, avec les mots de passe que vous avez notés.
- [ ] Photos : vérifier que les dates sont celles des prises de vue.
- [ ] Libérer de la place : d'abord avec **De plus d'un an**, puis ouvrir quelques photos.
- [ ] Gros fichiers et doublons : lancer la recherche avec vos vrais clouds.
- [ ] Sauvegarde des photos : l'activer vers un dossier d'essai, prendre une photo, fermer l'appli, et la retrouver dans le cloud plus tard.
- [ ] Partager une photo depuis la galerie vers MesDrives, dans un dossier chiffré.
- [ ] Garder un fichier hors connexion, attendre « à jour », passer en mode avion, puis l'ouvrir.
- [ ] Recherche dans le contenu : choisir un petit dossier, puis chercher un mot écrit dans un de ses PDF.
- [ ] Tri par date de création dans chaque cloud : « Créé le… » apparaît sous les fichiers.
- [ ] « Verrouiller maintenant » : les fichiers ne sont plus accessibles dans l'appli Fichiers.
- [ ] Mode avion : le message d'erreur est clair.
- [ ] **Ancien affichage** : l'activer, puis revenir au nouveau.

<a name="pc"></a>

## Lire le dossier chiffré sur un PC

Sur Windows, le plus simple est [MesDrives pour Windows](WINDOWS.md). Sans elle, rclone suffit : le dossier chiffré utilise le type `crypt` de [rclone](https://rclone.org) avec ses options par défaut.

1. Installez rclone et lancez `rclone config`.
2. Ajoutez votre Google Drive ou votre kDrive, par exemple sous le nom `GoogleDrive`.
3. Ajoutez un accès de type `crypt` :
   - `remote` : `GoogleDrive:Coffre` ;
   - chiffrement des noms de fichiers et de dossiers : valeurs par défaut ;
   - `password` : le mot de passe 1 ; `password2` : le mot de passe 2. Choisissez « Yes, type in my own password » pour les deux.
4. Vérifiez avec `rclone ls`, suivi du nom de l'accès et de deux-points.

Faites cet essai dès le début : il prouve que vos mots de passe sont bien sauvegardés.
