---
kind: release
version: 0.10.0
title: "Deploy a server profile to a remote host, and profiles in folders you choose"
summary: "A server profile deploys over SFTP or FTPS with a preview, a new profile can live in a folder you choose, and Profiles lists recent changes across a game's profiles."
highlights:
  - area: Servers
    title: Deploy a server profile to another computer
    text: The deploy dialog lists what will be uploaded and removed over SFTP or FTPS before anything is sent.
    image: /img/deploy-to-host-0-10-0.webp
  - area: Profiles
    title: Keep a new profile in a folder you choose
    text: New profile can start in a folder on another drive, picked with the folder button.
    image: /img/profile-folder-0-10-0.webp
  - area: Profiles
    title: A missing profile folder is listed, not lost
    text: Profiles shows the profile as damaged, with Locate folder and Forget.
    image: /img/profile-missing-0-10-0.webp
  - area: Profiles
    title: Recent changes across a game's profiles
    text: The Profiles page lists the latest changes from every profile of the game, and each row opens that profile's history.
    image: /img/recent-changes-0-10-0.webp
  - area: Sidebar
    title: Get mods above Play data
    text: The sidebar groups Browse and the other ways to get mods together, above the tabs that hold your play data.
    image: /img/get-mods-0-10-0.webp
---

Mortar can now deploy a server profile to another computer. Set the host in Settings, open the deploy dialog to see what will change, then deploy over SFTP or FTPS and watch the progress. A server profile also leaves out Thunderstore packages made for the client only.

A new profile can live in a folder you choose. When a profile's folder is gone, Profiles still lists it as missing and lets you locate it or forget it. The Profiles page also shows recent changes across all of a game's profiles, and the sidebar has a Get mods group above Play data.

Thunderstore loaders such as GDWeave, Lovely and Rivet now list and fetch their releases, so they install. Linked profiles keep their names, and Nexus sign-in says so when the system has no Secret Service. The catalog adds Nexus sources for more games, including Casualties: Unknown and Frozen Ship. Many screens redraw less when one row changes, and startup and Problems checks do less work.
