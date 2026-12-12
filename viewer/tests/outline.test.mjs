import assert from 'node:assert/strict'
import test from 'node:test'
import {headingOffset, headingTargets, sectionAt} from '../src/outline.ts'

test('the outline follows document order and keeps repeated titles distinct when the renderer skips a heading', () => {
  const rendered = [{textContent: 'Overview'}, {textContent: 'Results'}, {textContent: 'Results'}]
  const article = {querySelectorAll: () => rendered}
  const headings = [{text: 'Overview'}, {text: 'Results'}, {text: 'Results'}]
  assert.equal(headingTargets(article, headings)[2], rendered[2])
  headings.splice(1, 0, {text: 'Skipped'})
  const targets = headingTargets(article, headings)
  assert.equal(targets[1], undefined)
  assert.equal(targets[2], rendered[1])
  assert.equal(targets[3], rendered[2])
})

test('heading positions stay in note coordinates regardless of the viewport scroll or canvas scale', () => {
  const card = {}
  const heading = {offsetParent: card, offsetTop: 30153}
  const viewport = {offsetParent: card, offsetTop: 39, scrollTop: 0}
  assert.equal(headingOffset(viewport, heading), 30114)
  viewport.scrollTop = 28517
  assert.equal(headingOffset(viewport, heading), 30114)
})

test('scroll tracking handles insets, missing headings, short notes and the bottom of a long note', () => {
  const sections = [
    {index: 0, top: 40},
    {index: 2, top: 540},
    {index: 3, top: 890},
  ]
  assert.equal(sectionAt(sections, 0, 0), 0)
  assert.equal(sectionAt(sections, 520, 650), 0)
  assert.equal(sectionAt(sections, 528, 650), 2)
  assert.equal(sectionAt(sections, 649.5, 650), 3)
  assert.equal(sectionAt([], 100, 100), 0)
})
